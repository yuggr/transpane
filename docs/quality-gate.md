# 保守性 Quality Gate

この文書は Issue #10 で導入した保守性検査の運用定義である。設計の正本は
`docs/superpowers/specs/transpane-go-migration-design-v1.0.md` とし、ここでは
閾値・実行方法・必須と警告の分離・例外の扱いだけを定める。

## 1. 対象と基準

- 基準 commit: `de21a24451901609051e40874a9915ed145a9296`（PR #15 マージ後の main）
- 対象: `cmd/` と `internal/` の本番 Go コード。
- 除外: `*_test.go`、`src/` の Python、`tests/`、`scripts/`、`testdata/`、vendor、生成コード
  （生成 Go コードは存在しない）。
- ツールは `mise.toml` で固定する。

| ツール | バージョン | 用途 |
|---|---|---|
| Go | 1.27.4 | ビルド・テスト |
| golangci-lint | 2.15.0 | 必須 lint / 警告 lint / フォーマット |
| Omen | 5.1.0（`mise x rust@1.92.0 cargo:omen-cli@5.1.0`） | base/head 診断 |
| govulncheck | v1.10.0 | 脆弱性検査 |

Omen の GitHub Release バイナリは GLIBC 2.43 を要求し、CI の ubuntu-24.04
（GLIBC 2.39）では起動しない。再現性と互換性のため、`quality:diagnose` だけが
mise の cargo backend で `omen-cli 5.1.0` を Rust 1.92.0 からソースビルドする。
`mise x` の cargo install は CI run 間でキャッシュされないため、diagnostics job は
実行ごとに約 6–8 分のビルドを払う。他の job では Omen をインストールしない。

## 2. Baseline（#9 マージ後 main、同一スコープ）

### Omen 5.1.0

| 指標 | 値 |
|---|---:|
| 関数数 | 438 |
| 最大認知的複雑度 | 15 |
| p95 / p90 / p50 | 12 / 9 / 2 |
| 合計認知的複雑度 | 1580 |
| 認知的複雑度 >15 の関数 | 0 |
| 最大ファイル行数 | 559（`internal/transcript/discover.go`） |
| 400 行超 / 600 行超のファイル | 3 / 0 |
| 重複グループ / 重複行 | 1 / 9 |

### golangci-lint 2.15.0

Omen と gocognit は計測値が一致しない。gocognit は無名関数（closure）の分岐を
外側の関数へ加算するため、`discoverCodex` は Omen 8 / gocognit 43 となる。
この差を前提に、必須検査は gocognit の実測値を baseline とする。

| 指標 | 実測 |
|---|---|
| gocognit >15 の本番関数 | 6（下表） |
| gocyclo >15 の本番関数 | 5 |
| funlen >50 文の本番関数 | 1（`(*App).handlePickerKey`、61 文） |
| nestif（min 5）の本番関数 | 0（採用せず。gocognit と重複するため） |
| depguard 違反 | 0 |

gocognit の既存超過（維持を許可する baseline）:

| ファイル | 関数 | gocognit | 許可範囲 |
|---|---|---:|---|
| `internal/monitor/worker.go` | `(*Monitor).translationLoop` | 16 | 16 のみ |
| `internal/monitor/worker.go` | `(*Monitor).translateSegment` | 16 | 16 のみ |
| `internal/protection/split.go` | `SplitProtected` | 38 | 16–38 |
| `internal/transcript/discover.go` | `discoverCodex` | 43 | 16–43 |
| `internal/transcript/reader.go` | `(*Reader).scanFile` | 16 | 16 のみ |
| `internal/tui/markup.go` | `markdownCodeLines` | 19 | 16–19 |

許可範囲は「現在値以下なら通す」ための baseline であり、範囲を超える悪化・
新しい関数の超過は失敗する。関数を改名した場合は baseline の更新が必要になる
（review 対象）。baseline はパッケージの直下の Go ファイルと関数名で照合し、
同一パッケージ内のファイル移動を許可する。別パッケージへの移動は baseline 更新が必要。

## 3. 必須検査（失敗すると非ゼロ終了）

`mise run check`（`go vet` / `go test` / `golangci-lint run`）と、CI の `test`
job（加えて `golangci-lint fmt --diff` / `govulncheck`）:

```sh
go vet ./...
go test ./...
golangci-lint run ./...      # .golangci.yml
golangci-lint fmt --diff
govulncheck ./...
```

`.golangci.yml` の必須項目:

| 検査 | 基準 | 根拠 |
|---|---|---|
| gocognit | 15 以下。既存 6 関数のみ範囲付き baseline | #9 後の実測。Omen 0 件との差は closure 帰属 |
| depguard | 下記の依存境界 | 設計書 §4 の一方向依存のうち、現状で成立する境界 |
| 既存 lint | bodyclose, contextcheck, errorlint, gosec, nolintlint, sqlclosecheck, standard | 既存検査を維持 |

依存境界（`cmd → cli → tui/monitor → transcript/protection/cache/translate → domain/config`）:

- `domain` / `config` は internal package を import しない。
- `cache` / `protection` / `transcript` / `translate` は CLI・TUI・monitor など上方向を import しない。
- `monitor` は `cli` / `tui` を import しない。
- `tui` は `cli` / `cache` / `translate` を import しない。
- `cmd` は `cache` / `monitor` / `protection` / `transcript` / `translate` を直接 import しない。

golangci-lint の終了コードは 0（問題なし）または 1（違反あり）で、必須 job を失敗させる。

## 4. 警告検査（失敗しない）

```sh
mise run quality:advisory
```

- `scripts/quality/lint-advisory.sh`: `.golangci-advisory.yml` の gocyclo（>15）と
  funlen（>50 文）を実行する。golangci-lint の「違反あり」終了コード 1 は警告として
  扱い、wrapper は 0 で終了する。設定不正・ツール異常（1 以外）はそのまま非ゼロ。
- `scripts/quality/file-lines.sh`: 本番 Go の物理行数（末尾空行を除く）を数え、
  400 行超を警告、600 行超を設計レビュー対象として表示する。検出時も 0 で終了する。
- 重複は Omen `clones` の診断（§5）でレビューする。golangci-lint の `dupl` は
  既存重複に対して同じ情報を二重に出すため採用しない。
- 警告は GitHub Actions の Job Summary に出力する。

baseline 時点の警告は gocyclo 5 件、funlen 1 件、400 行超 3 件。警告には
機械的な Ratchet を設けず、新規の悪化をレビューで判断する。gocyclo/funlen は
関数行が同じでも `uniq-by-line: false` により両方が表示される。

`issues.uniq-by-line: false` を必須・警告の両設定に置き、同一関数行の gocognit と
gocyclo/funlen が互いを隠さないようにしている。

## 5. 継続的診断（Omen、失敗しない）

```sh
BASE_REF=origin/main mise run quality:diagnose
```

- `scripts/quality/diagnose.sh` が base と head の commit を `git archive` で
  同一条件の一時ツリーへ展開し、`scripts/quality/omen_report.py` が Omen 5.1.0 で
  認知的複雑度（最大・p95・合計・関数数・>15）、ファイル行数、重複、変更リスクを
  base/head 比較して Markdown を出力する。変更リスクはファイル絞り込みに対応しない
  Omen diff のためリポジトリ全体が対象。指定 head の一時 worktree で
  実行し、PR の merge checkout やローカルの別 HEAD を混入させない。
- base は `git merge-base BASE_REF HEAD`。PR では base SHA と PR head、push では
  before SHA または `origin/main` を使う。
- 数値の増加だけで job を失敗させない。Omen のバージョン不一致、JSON 不正、
  実行失敗・必須スキーマの欠落は `FAILED` として非ゼロ終了する。Omen で取得しない指標（TDG、
  履歴 churn）は `NOT MEASURED` と明記する。
- 診断は CI の `diagnostics` job で `$GITHUB_STEP_SUMMARY` に出力する。

## 6. 合成コードによる検証

```sh
mise run quality:selftest
```

`scripts/quality/selftest.py` が一時モジュールで実設定を使い、次を検証する。

- 新規の gocognit 超過、関数本体だけの変更による超過、変更していないファイルの超過
- ファイル移動後の正常ファイル（偽陽性なし）と違反ファイル（検出継続）
- 通常関数の改名（偽陽性なし）と baseline 関数の改名（baseline 更新が必要）
- 15 以下の正常追加、実 baseline 6 件それぞれの維持・改善・上限超過・同一パッケージ内の移動
- 実 baseline 6 件と同名の関数を別パッケージへ新規追加したときの違反検出
- Omen のスキーマ欠落をゼロ値としないこと、混在する重複グループの本番部分の集計
- 指定 head と異なる checkout からの診断と一時 worktree の後片付け
- depguard の許可方向と違反方向
- gocyclo / funlen の警告と wrapper の終了コード 0
- 400 行 / 600 行の警告分離

## 7. レビューと例外

以下は通常の機能変更とは分けて明示的にレビューする。

- `.golangci.yml`、`.golangci-advisory.yml`（閾値・baseline・除外）
- `scripts/quality/**`
- `.github/workflows/**`、`.github/CODEOWNERS`
- `mise.toml` の品質タスクとツール固定
- `AGENTS.md`、この文書
- `nolint` の追加、または必須検査の除外追加

`.github/CODEOWNERS` で上記の review を自動依頼する。ただし main の Ruleset は
code owner review を必須にしていないため、これは強制ではない（§8）。

例外を追加する場合は、対象・根拠・承認・見直し条件を同じ PR に記録する。
指標を下げるだけの関数分割、期待値変更、lint 抑制、閾値の無断緩和は行わない。

## 8. CI とマージ阻止

- CI は `.github/workflows/check.yml` の `test` / `quality` / `diagnostics` /
  `race` / `build`。すべて `permissions: contents: read` で、secrets と write 権限を
  使わない。`pull_request_target` は使わない。
- 2026-11-30 時点の main Ruleset `protect main` は deletion / non-fast-forward /
  pull request を必須にするが、**required status checks は未設定**。
- したがって現状は、CI が失敗しても GitHub のマージを強制阻止しない。required
  checks に `test` / `quality` / `race` / `build` を追加する運用変更は、リポジトリ
  管理者の承認後に別途行う（本 PR では設定を変更しない）。
- 診断 job は必須候補に含めない。数値の増加でマージを止めないため。

## 9. 既知の制約

- gocognit と Omen の値は一致しない。必須は gocognit、診断は Omen と役割を分ける。
- gocognit の baseline はパッケージのパスと関数名で照合する。baseline 関数の改名や
  別パッケージへの移動には baseline 更新が必要。同一パッケージ内のファイル移動は許可。
  別パッケージやサブパッケージの同名関数には除外を適用しない。
- baseline は固定上限であり、PR の base/head の値を毎回比較する Ratchet は未実装。
  例えば 38 → 20 に改善した後も baseline を更新しなければ 20 → 30 を許可する。
  改善時にはレビューで baseline を引き下げる。削除した baseline 関数の除外も削除する。
  独自比較基盤を増やさず、絶対上限と診断から段階導入する（Issue #10 §3）。
- Omen の変更リスクは git 履歴に依存する。履歴のない環境では `NOT MEASURED` になる。
- 絶対上限と範囲付き baseline の併用。gocognit の既存超過は 6 関数だけで、
  すべて §2 の範囲付き baseline に列挙している。baseline 外の既存超過は 0 件。
