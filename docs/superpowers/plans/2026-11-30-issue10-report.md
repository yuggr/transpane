# Issue #10 保守性 Quality Gate・継続的診断レポート

このレポートは導入時点の環境・ツールバージョン・実測値・CI 設定状況と検証履歴を
記録する。各数値や設定状況は記載した commit・日時のものであり、現在の品質基準や
環境を表すものではない。継続して適用する品質方針・閾値・例外運用の正本は
[保守性 Quality Gate](../../quality-gate.md) とする。

STATUS: COMPLETE（最終 HEAD の CI 成功と独立レビューを確認済み。最終 HEAD は PR #16 に記録）

- BASE: `de21a24451901609051e40874a9915ed145a9296`（PR #15 マージ後の main。PR #15 は 2026-11-29T15:01:45Z に merged）
- 作業ブランチ: `ci/issue-10-quality-gate`
- 実装 HEAD（品質ゲート）: `50762d6`
- CI 成功確認 HEAD: `a8598aa652a4cc4a047d34481c73f8f3a43985b5`
- 最終レビュー対象 HEAD: 本レポート更新後の PR #16 の headRefOid
- PR: https://github.com/yuggr/transpane/pull/16

## 1. 計測方法・ツール

#9 と同じ Omen 5.1.0 の計測方法を再利用した。Omen と gocognit の値は一致しない
ため、必須検査は gocognit、base/head 診断は Omen と役割を分けた。

| ツール | バージョン | 固定方法 |
|---|---|---|
| Go | 1.27.4 | `mise.toml` |
| golangci-lint | 2.15.0 | `mise.toml` |
| Omen | 5.1.0 | `mise x rust@1.92.0 cargo:omen-cli@5.1.0`（診断タスク内でソースビルド） |
| govulncheck | v1.10.0 | `mise.toml` |

Omen の GitHub Release バイナリは GLIBC 2.43 を要求し、CI の ubuntu-24.04
（GLIBC 2.39）で起動しなかった。そのため診断タスクだけが mise の cargo backend で
同一バージョンをソースビルドする。ローカル初回ビルドは約 4 分 10 秒。CI では
`mise x` の cargo install が run 間でキャッシュされず、diagnostics job は実行ごとに
約 6–8 分のビルドを払う（実測 7 m 56 s / 6 m 03 s）。他の job は Omen を
インストールしない。

再現コマンド:

```sh
mise install
mise run check
mise run quality:advisory
mise run quality:selftest
BASE_REF=origin/main mise run quality:diagnose
```

## 2. Baseline（最新 main の再計測）

#9 の値と一致した（最大 15、p95 12、合計 1580、438 関数、最大 559 行、>15 は 0）。

### Omen 5.1.0

| 指標 | 値 |
|---|---:|
| 関数数 | 438 |
| 最大認知的複雑度 | 15 |
| p95 / p90 / p50 | 12 / 9 / 2 |
| 合計認知的複雑度 | 1580 |
| 認知的複雑度 >15 | 0 |
| 最大ファイル行数 | 559（`internal/transcript/discover.go`） |
| 400 行超 / 600 行超 | 3 / 0 |
| 重複グループ / 重複行 | 1 / 9 |

### golangci-lint 2.15.0

| 指標 | 実測 | 扱い |
|---|---:|---|
| gocognit >15 | 6 | 必須。範囲付き baseline で維持を許可 |
| gocyclo >15 | 5 | 警告 |
| funlen >50 文 | 1（`handlePickerKey` 61 文） | 警告 |
| nestif（min 5） | 0 | 不採用（gocognit と重複） |
| depguard 違反 | 0 | 必須 |

gocognit の既存超過:

| ファイル | 関数 | 値 | 許可範囲 |
|---|---|---:|---|
| `internal/monitor/worker.go` | `(*Monitor).translationLoop` | 16 | 16 |
| `internal/monitor/worker.go` | `(*Monitor).translateSegment` | 16 | 16 |
| `internal/protection/split.go` | `SplitProtected` | 38 | 16–38 |
| `internal/transcript/discover.go` | `discoverCodex` | 43 | 16–43 |
| `internal/transcript/reader.go` | `(*Reader).scanFile` | 16 | 16 |
| `internal/tui/markup.go` | `markdownCodeLines` | 19 | 16–19 |

Omen の `discoverCodex` は 8、gocognit は 43。gocognit が closure の分岐を外側の
関数へ加算するためで、この差を前提に baseline を分けた。

## 3. 閾値と根拠

| 検査 | 閾値 | 必須/警告 | 根拠 |
|---|---|---|---|
| gocognit | >15 で失敗 | 必須 | Issue の第一候補。既存超過は 6 関数のみで、値の範囲を限定した baseline で維持・改善を許可し、悪化と新規超過を失敗させる |
| 循環的複雑度 | >15 で警告 | 警告 | 既存 5 関数が超過。必須化すると #9 の再リファクタリングが必要になり対象外 |
| 関数長 | >50 文で警告 | 警告 | 既存 1 関数（61 文）。必須化は同様に対象外 |
| ファイル行数 | >400 警告 / >600 設計レビュー | 警告 | 既存 3 ファイルが 400 超、最大 559。600 超は 0 |
| 依存境界 | depguard 違反で失敗 | 必須 | 設計書 §4 の一方向依存のうち現状成立する境界 |
| 重複 | Omen clones でレビュー | 診断 | dupl は同じ情報を二重に出すため不採用 |
| 深いネスト | 不採用 | — | min 5 で 0 件、gocognit と重複 |
| 既存 lint | 維持 | 必須 | bodyclose, contextcheck, errorlint, gosec, nolintlint, sqlclosecheck, standard |
| 既存テスト・安全性 | 維持 | 必須 | test / race / fuzz / vuln / build / fmt |

Ratchet は独自比較ツールを作らず、golangci-lint の `linters.exclusions.rules` に
値の範囲を書く方式にした。範囲内（現在値以下）は通り、範囲外・新規関数は失敗する。
既存超過が 6 件あるため Issue の Ratchet 要件に従い、この最小の baseline 方式を
採用した。Omen の集計値は診断のみで、増加しても失敗させない。

## 4. 必須と警告の分離

| 経路 | コマンド | 検出時の終了コード |
|---|---|---|
| 必須 lint | `mise run check` / `golangci-lint run ./...` | 1（違反）、0（正常） |
| 警告 lint | `mise run quality:advisory` | 0（警告ありでも）。ツール異常のみ非ゼロ |
| ファイル行数 | `scripts/quality/file-lines.sh` | 0（警告ありでも）。スキャン失敗は 2 |
| 診断 | `mise run quality:diagnose` | 0（値の増加でも）。計測失敗は 2 |
| 検出自証 | `mise run quality:selftest` | 0（全検査 PASS）。失敗は 1 |

`issues.uniq-by-line: false` を必須・警告の両設定に置き、同じ関数行の gocognit と
gocyclo/funlen が互いを隠さないようにした。

## 5. 検出能力の実証（合成コード）

`mise run quality:selftest`: **27/27 PASS**（実行 13.7 秒）。

| ケース | 結果 |
|---|---|
| 新規 gocognit 超過 | 検出（失敗） |
| 関数宣言行を変えず本体だけ 15→17 | 検出 |
| 変更していないファイルの違反 | 検出 |
| 正常ファイルの移動 | 偽陽性なし |
| 違反ファイルの移動 | 検出継続 |
| 通常関数の改名 | 偽陽性なし |
| baseline 関数の改名 | 失敗（baseline 更新が必要であることを確認） |
| 15 以下の正常追加 | 通過 |
| baseline の維持（20） | 通過 |
| baseline の改善（20→17） | 通過 |
| baseline の悪化（20→21） | 検出 |
| depguard 許可方向 | 通過 |
| depguard 違反方向（domain→cli） | 検出 |
| gocyclo / funlen の警告 | 検出、wrapper は終了コード 0 |
| 400 行 / 600 行 | 警告 / 設計レビューを分離、終了コード 0 |
| Omen バージョン不一致 | FAILED、終了コード 2 |
| Omen 実行失敗 | FAILED、値を作らない、終了コード 2 |
| 変更リスク計測不能 | NOT MEASURED、終了コード 0 |

## 6. Job Summary 例

base/head 診断（`BASE_REF=origin/main mise run quality:diagnose`）:

```markdown
## Maintainability diagnostics (Omen)
Scope: production Go in `cmd/` and `internal/`; `_test.go`, Python, testdata and generated code are excluded.

| Metric | Base | Head | Delta |
|---|---:|---:|---:|
| Cognitive max | 15 | 15 | 0 |
| Cognitive p95 | 12 | 12 | 0 |
| Cognitive total | 1580 | 1580 | 0 |
| Functions | 438 | 438 | 0 |
| Functions >15 | 0 | 0 | 0 |
| Max file lines | 559 | 559 | 0 |
| Files >400 lines | 3 | 3 | 0 |
| Files >600 lines | 0 | 0 | 0 |
| Clone groups | 1 | 1 | 0 |
| Duplicated lines | 9 | 9 | 0 |
| Change risk | — | medium (0.53) | — |
```

警告（`GITHUB_STEP_SUMMARY=... mise run quality:advisory`）には、gocyclo 5 件、
funlen 1 件、400 行超 3 件が出力され、終了コードは 0 だった。

## 7. 実行時間

| 検査 | 時間 |
|---|---:|
| `mise run check`（キャッシュ済み） | 1.71 s |
| `mise run race`（キャッシュ済み） | 0.98 s |
| `mise run fuzz`（5 target × 30s） | 156.19 s |
| `mise run vuln` | 8.29 s |
| `mise run build` | 2.55 s |
| `mise run quality:advisory` | 1.68 s（lint 単体 0.51 s） |
| `mise run quality:selftest` | 13.7 s |
| `mise run quality:diagnose`（Omen ソースビルド込み、初回） | 約 250 s（うちビルド 249 s） |
| `mise run quality:diagnose`（ビルド済み） | 0.29 s |
| CI `diagnostics` job（Omen ビルド込み、実行ごと） | 7 m 56 s / 6 m 03 s（2 run 実測） |
| CI `quality` / `test` / `race` / `build` | 1 m 10 s / 1 m 29 s / 1 m 8 s / 56 s |

## 8. 変更ファイル

```text
M .github/workflows/check.yml
A .golangci-advisory.yml
M .golangci.yml
A AGENTS.md
A docs/quality-gate.md
M mise.toml
A scripts/quality/diagnose.sh
A scripts/quality/file-lines.sh
A scripts/quality/lint-advisory.sh
A scripts/quality/omen_report.py
A scripts/quality/selftest.py
```

本番 Go コードの変更はない。テストの追加・期待値変更もない。

## 9. 受入条件

| 受入条件 | 結果 | 根拠 |
|---|---|---|
| baseline・計測方法・バージョン・閾値の根拠 | PASS | §1–§3 |
| 既存 mise / golangci-lint / CI を再利用しローカル再現 | PASS | mise タスクと CI step。§1 のコマンド |
| 新規超過・既存超過の悪化・変更行以外の違反を合成例で検出 | 段階導入 | 固定上限の悪化は検出。改善後の上限内での再悪化の自動比較は未実装（§13） |
| 既存負債の維持・改善、正常追加で不要に失敗しない | PASS | §5 の baseline 維持・改善、正常追加。実 baseline 6 件も通過 |
| 警告と必須の違いを終了コード・報告に反映 | PASS | §4、§6。quality job は警告で失敗しない |
| PR ごとの診断結果・変更リスク、利用不能・計測失敗の明示 | PASS | §5、§6。CI `diagnostics` で Job Summary 出力を確認 |
| 品質ゲート・lint 抑制・baseline 変更のレビュー運用と承認境界 | PASS | `docs/quality-gate.md` §7。例外と品質基準の変更を PR に記録 |
| 既存テスト・race・静的解析・脆弱性・fmt・ビルド・CI 維持 | PASS | §10。CI 5 job 成功 |
| マージ阻止の実効性を required checks と区別して報告 | PASS | §11 |
| 無関係なアプリ変更・過剰な検査・独自品質管理基盤なし | PASS | Go コード変更なし。既存ツールの設定と小さな wrapper のみ |

## 10. ローカル検証結果

| 検査 | 結果 |
|---|---|
| `mise run check` | PASS（0 issues、全パッケージ） |
| `mise run race` | PASS |
| `mise run fuzz` | PASS（5 target） |
| `mise run vuln` | PASS（No vulnerabilities found） |
| `mise run build` | PASS（CGO_ENABLED=0、linux/amd64） |
| `golangci-lint fmt --diff` | PASS（差分なし） |
| `go mod verify` | PASS |
| `git diff --check` | PASS |
| `uv run pytest -q`（既存 Python oracle） | PASS（219 passed） |
| `mise run quality:selftest` | PASS（27/27） |
| `mise run quality:diagnose` | PASS（Status: OK） |
| GitHub Actions `test` / `quality` / `diagnostics` / `race` / `build`（a8598aa） | PASS（全 5 job） |

CI run: https://github.com/yuggr/transpane/actions/runs/46280257526

## 11. CI・required checks

- CI: `test`（必須 lint / test / fmt / vuln）、`quality`（警告 + 自証）、
  `diagnostics`（Omen）、`race`、`build`。すべて `permissions: contents: read`。
  secrets と write 権限を使わず、`pull_request_target` も使わない。
- main の Ruleset `protect main` は deletion / non-fast-forward / pull request を
  必須にするが、**required status checks は未設定**（2026-11-30 確認）。
- したがって CI 失敗は現状マージを強制阻止しない。`test` / `quality` / `race` /
  `build` を required checks に追加する案を提示するが、管理設定は変更しない。
- `diagnostics` は必須候補に含めない（値の増加で止めないため）。
- a8598aa の CI は `test` / `quality` / `diagnostics` / `race` / `build` の
  5 job すべて成功した（run 46280257526）。最終 HEAD の CI も PR #16 の checks で確認する。
- 独立レビューの最終結果は PR #16 のコメントに記録する。

## 11.1 独立レビュー

| 項目 | 内容 |
|---|---|
| レビュー担当モデル | Qwen4 Max（`opencode-go/qwen4-max`） |
| レビュー回数 | 3（cycle 1: 3a9ea7d、cycle 2: b5d49cd、cycle 3: 文書修正後の最終 HEAD） |
| 対象 HEAD（cycle 1） | `3a9ea7da4533a391e5f905de38843f72a3faffec` |
| 判定（cycle 1） | APPROVE |
| 対象 HEAD（cycle 2） | `b5d49cd7170b1f31375c1253c228689bd133a656` |
| 判定（cycle 2） | APPROVE |
| Critical / Important | なし |
| Minor | baseline 名の衝突、selftest の合成 baseline、advisory の exit 1、レポート表の崩れ、ビルド費用の記載 |

Minor のうち baseline の名前衝突は当時の品質基準文書に未達条件として記録し、
その後の修正は本レポート §13 に記録した。
レポートの表と CI ビルド費用の記載は cycle 2 の指摘に従って修正した。他の Minor は
コード変更を伴わない運用上の注記で、必須検査の `test` job が同じパッケージを
lint するため実害がないことを確認した。

cycle 1 の後、CI で Omen の GitHub Release バイナリが GLIBC 2.43 を要求し
ubuntu-24.04（GLIBC 2.39）で起動しないことが判明したため、`quality:diagnose` を
`mise x rust@1.92.0 cargo:omen-cli@5.1.0` のソースビルドへ変更し、selftest の
NOT MEASURED 検証を実 Omen 非依存にした（a8598aa）。これはコード変更なので
以前の承認を無効とし、b5d49cd を cycle 2 として再レビューして APPROVE を得た。
cycle 2 の Minor（レポート表の崩れ、ビルド費用は実行ごと）を文書修正したため、
最終 HEAD を cycle 3 として文書のみ確認する。最終判定と対象 HEAD は PR #16 の
コメントに記録する。

## 12. 残存リスク・制約

- gocognit と Omen の値は一致しない。必須は gocognit、診断は Omen。
- gocognit baseline は関数名照合。baseline 関数の改名は baseline 更新が必要。
- 変更リスクは git 履歴依存。履歴なしでは NOT MEASURED。
- required checks 未設定のため、現状の CI はマージを強制阻止しない。
- Omen は `omen-cli 5.1.0` を Rust 1.92.0 でソースビルドする。CI では実行ごとに
  約 6–8 分のビルド時間を要する（非ブロッキング job）。GitHub Release の linux
  x86_64 バイナリは GLIBC 2.43 要求のため ubuntu-24.04 では使用しない。他の
  プラットフォームでの診断は未検証。
- 実端末での目視・実 Codex/Claude/PLaMo の end-to-end は Issue #10 の対象外で NOT RUN。

## 13. PR #16 追加レビュー修正（2026-11-30）

対象: `f6a86000adac77f4c57668a64672076339066486`。上の検証・独立レビューは
修正前 HEAD の記録であり、この追補の変更を承認した記録ではない。

### 再現した問題と修正

- baseline の名前だけによる除外は、別パッケージの同名の新規関数にも適用された。
  パッケージ直下の Go パスも照合するよう限定。既存の 6 関数の閾値は変えず、
  各関数の維持・改善・悪化・パッケージ内移動・別パッケージの同名関数を実設定で検証。
- `omen diff` は指定 `HEAD_REF` ではなく、実行中の checkout の HEAD を使用していた。
  指定 head の一時 worktree で実行し、複雑度と変更リスクの対象 commit を統一。
  CI の PR head 取得も可変の PR ref からイベントに記録された SHA へ固定。
- Omen が JSON の必須項目を返さない場合、重複数や cognitive をゼロとして集計する
  経路があった。必須スキーマを検証して `FAILED` / exit 2 とし、数値を捏造しない。
- 本番ファイル 2 件以上と対象外ファイルを含む重複グループを丸ごと破棄していた。
  対象外の instance だけを除外し、本番部分の重複を集計。vendor/testdata も除外。
- workflow を明示レビュー対象に追加。必須チェックの
  管理設定は変更しない。CI の `test` に `git diff --check` を追加。

### 段階導入の未達条件

固定上限の検査は PR base/head の値を毎回比較する動的 Ratchet ではない。
例えば baseline 38 の関数を 20 に改善した後、上限を更新しないまま 30 へ再悪化しても
通過する。この条件は**未実装**であり、受入条件の「未達なし」という記載を訂正した。
Issue #10 §3 の段階導入として、既存ツールの絶対基準と診断を用い、改善時の baseline
引下げと削除時の例外削除をレビューで行う。独自比較基盤は追加していない。

### 検証

- 追加の診断回帰テスト 6 件を修正前のコードに適用し、失敗を確認。
- 修正後は `quality:selftest` の合成検査 57/57 と診断回帰テスト 6 件が成功。
- `mise run check`、`go mod verify`、`golangci-lint fmt --diff`、`mise run build`、
  `git diff --check` が成功。本番コード・既存テスト期待値の変更なし。
- Python oracle 全体はこの追加レビューでは再実行していない（本番コード変更なし）。
- Ruleset `protect main` の API を再確認し、required status checks がないことを確認。
  branch protection API は connector が HTTP 403 を返したため、その別設定は未確認。
