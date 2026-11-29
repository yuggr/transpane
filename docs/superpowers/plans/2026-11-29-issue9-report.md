# Issue #9 責務分離・認知的複雑度改善レポート

STATUS: COMPLETE

- BASE: `1d4c93e30b445386fe33d5944ce456fd2a75022a`（最新 main）
- 計測対象コード HEAD: `779b70d`（本レポートのコミットを含まない）
- 作業ブランチ: `refactor/issue-9-responsibility-complexity`
- PR: https://github.com/yuggr/transpane/pull/15

## 1. 計測方法

### ツールとバージョン

| ツール | バージョン | 用途 |
|---|---|---|
| Omen | 5.1.0 | 関数別 cognitive / cyclomatic complexity、物理行数 |
| Go | 1.27.4 | 対象コードのビルド・テスト |
| golangci-lint | 2.15.0 | vet / lint / gofumpt / goimports |
| govulncheck | v1.10.0 | 脆弱性検査 |

Omen は第一候補として `omen complexity --help` と実行結果を確認した。Go ファイルを `language: "Go"` として解析し、関数ごとに `metrics.cognitive`、`metrics.cyclomatic`、`metrics.lines`、`metrics.max_nesting` を返す。Omen の設定ファイルは使用せず、既定設定で実行した。

### 再現コマンド

```bash
omen --version
go version

# 全リポジトリを JSON で計測
omen complexity -p . -f json > /tmp/omen.json

# 本番 Go コード（テスト・Python を除外）の関数一覧
jq -r '.files[]
  | select(.language == "Go" and (.file | endswith("_test.go") | not))
  | .file as $file
  | .functions[]
  | [$file, .name, .metrics.cognitive, .metrics.cyclomatic, .metrics.lines]
  | @tsv' /tmp/omen.json
```

### 対象範囲

- 対象: `cmd/**/*.go` と `internal/**/*.go` のうち `_test.go` を除く本番コード。
- 除外: `*_test.go`、`src/` の Python 実装、`tests/`、`scripts/`、`testdata/`。
- 生成コード: 対象期間のリポジトリに生成 Go コードは存在しない。
- Before は `git show 1d4c93e:<path>` の内容を同じ Omen 5.1.0 で計測した。After は作業ツリーを同一コマンドで計測した。

### 集計方法

- 関数数: 上記対象の全関数。
- 最大値: 関数別 cognitive の最大値。
- 合計: 関数別 cognitive の単純合計。
- p95 / p90 / p50: 関数別 cognitive を昇順に並べた nearest-rank 法。順位は `ceil(p/100 * n)`（1 始まり）。
- ファイル物理行数: 末尾の空行を除いた行数。`wc -l` ではなく、末尾空行を strip して数えた。
- テストコードと本番コードは混在させていない。

## 2. 全体指標の Before / After

| 指標 | Before | After | 差分 |
|---|---:|---:|---:|
| 最大認知的複雑度 | 56 | 15 | -41 |
| p95 | 17 | 12 | -5 |
| p90 | 12 | 9 | -3 |
| p50 | 2 | 2 | 0 |
| 合計認知的複雑度 | 1686 | 1580 | -106（-6.3%） |
| 平均認知的複雑度 | 4.47 | 3.61 | -0.86 |
| 関数数 | 377 | 438 | +61（+16.2%） |
| cognitive > 15 の関数数 | 20 | 0 | -20 |
| cognitive > 10 の関数数 | 43 | 32 | -11 |
| 2 行以下の関数数 | 24 | 24 | 0 |
| 最大循環的複雑度 | 39 | 29 | -10 |
| 循環的複雑度 p95 | 14 | 10 | -4 |
| 合計循環的複雑度 | 1745 | 1817 | +72（+4.1%） |
| 本番 Go ファイル数 | 29 | 38 | +9 |
| 最大ファイル物理行数 | 1329（`internal/monitor/monitor.go`） | 559（`internal/transcript/discover.go`） | -770 |

関数数が増えたのは Extract Method で既存関数の本体を補助関数へ移したためである。2 行以下の関数は 24 個のまま増えておらず、薄い wrapper の量産はしていない。合計循環的複雑度の増加は関数数の増加に伴うもので、1 関数あたりの平均は 4.63 から 4.15 へ下がった。合計 cognitive は分岐を削除せずに 106 減らした。

## 3. 改善対象の選定理由

Issue 本文の優先順位に加え、Before 計測で cognitive > 15 だった 20 関数をすべて対象にした。行数順位だけでは選んでいない。

- `internal/monitor/monitor.go` は 1329 行・56 関数・cognitive 合計 253 で、イベントループ、セッション世代、履歴、poll、翻訳、worker が 1 ファイルに集中していた。Issue の第一候補であり、状態所有者を変えずにファイル分離できる。
- `internal/cli/args.go` の `parseArgs` は cognitive 56 で全体最大だった。行数は 105 行だが、グローバル引数とサブコマンド引数の分岐が 1 関数に混在していた。
- `internal/tui/picker.go` は 946 行で、選択状態、検索、キー操作、行描画、ラベル衝突解決、時刻表示が混在していた。`pathDiscriminators` 36、`pickerView` 30、`projectLabels` 26 が高複雑度だった。
- `internal/config/config.go` の `LoadFrom` 31、`ValidateBaseURL` 19 は、設定ファイル読込・キー検証・値解決・URL 検証が 1 関数に混在していた。
- `internal/transcript` では `extractCodexTitle` 29、`ReadCodexMeta` 28、`claudeContentText` 27、`extractClaudeTitle` 25、`scanFile` 24、`claudeTailTitle` 21 が、境界付き読み取りと抽出条件の入れ子で理解しにくかった。
- `internal/protection/spans.go` の `find` 20、`internal/cache/cache.go` の `initialize` 17 も、探索と初期化の段階が 1 関数に混在していたため対象にした。
- `internal/tui/markup.go` の `highlightInlineCode` 20 と `internal/tui/app.go` の `Update` 17 は、TUI の描画・入力処理の凝集度を上げるため対象にした。

## 4. 責務分離の前後構成

### internal/monitor

| Before | After | 責務 |
|---|---|---|
| `monitor.go` 1329 行 | `monitor.go` 310 行 | 型定義、初期化、公開 API、スナップショット |
| 同上 | `loop.go` 102 行 | 単一イベントループ、終了処理、reader/translation 応答の振り分け、status 発行 |
| 同上 | `session.go` 256 行 | セッション切替、世代管理、scan/read の初期読込、再構築、停止 |
| 同上 | `history.go` 92 行 | 履歴要求、ページ読込、先頭への反映 |
| 同上 | `poll.go` 146 行 | 増分 poll、メッセージ反映、view 状態更新、公開スナップショット |
| 同上 | `translation.go` 323 行 | 予約、dispatch、権限確認、結果反映、再接続、再試行 |
| 同上 | `worker.go` 172 行 | reader worker、translation worker、セグメント翻訳 |
| `scheduler.go` 197 行 | 変更なし | キュー上限・優先度・世代取消 |
| `view.go` 119 行 | 変更なし | View の複製・状態計算 |
| `status.go` 32 行 | 変更なし | Status 型 |

パッケージ合計は 1677 行から 1749 行へ 72 行増えた。増分は関数宣言、import、早期 return の記述によるもので、新しい goroutine、状態所有者、interface、パッケージは追加していない。

### internal/tui

| Before | After | 責務 |
|---|---|---|
| `picker.go` 946 行 | `picker.go` 351 行 | 選択状態、検索、移動、キー操作、選択確定 |
| 同上 | `picker_view.go` 349 行 | レイアウト、一覧・詳細描画、行の幅調整、相対時刻 |
| 同上 | `picker_labels.go` 307 行 | プロジェクト名、ID、パス discriminator、衝突解決 |
| `app.go` 539 行 | `app.go` 331 行 | Model、Update、キー、Monitor listener、コマンド |
| 同上 | `view.go` 231 行 | レイアウト、本文構築、折返し、スクロール anchor |
| `markup.go` 194 行 | `markup.go` 203 行 | インラインコード走査（補助関数を追加） |
| `styles.go` 186 行 | 変更なし | スタイルと幅計算 |
| `sanitize.go` 18 行 | 変更なし | ANSI サニタイズ |

TUI の表示契約（40/60/80/120 セル、折返し、anchor、CJK、NO_COLOR、既存キー）は変更していない。

### その他

- `internal/transcript`: `discover.go`、`reader.go`、`catalog.go`、`extract.go` 内で、境界読み取り、走査、タイトル抽出、content 分類を補助関数へ分離した。パッケージ構成は変更していない。
- `internal/cli/args.go`: グローバル引数、サブコマンド引数、最終検証を分離した。エラー文言と評価順序は維持した。
- `internal/config/config.go`: 設定ファイル読込、トップレベル検証、translation 検証、値解決、URL 検証段階を分離した。検証順序とエラー文言は維持した。
- `internal/protection/spans.go`: 開始位置の妥当性判定を分離した。
- `internal/cache/cache.go`: ディレクトリ確認、DB ファイル確認、DB open を分離した。権限・障害メッセージは維持した。

## 5. 残存する複雑度 15 の関数

cognitive > 15 の関数は 0 件。cognitive = 15 の関数は次の 7 件で、いずれも改善目安の上限内であり、これ以上の分割は契約の評価順序や状態遷移を読みにくくすると判断して維持した。

| ファイル | 関数 | cognitive | cyclomatic | 維持理由 |
|---|---|---:|---:|---|
| `internal/domain/types.go` | `hasNumericOffset` | 15 | 11 | 今回未変更。offset 表現の判定を 1 か所に保つ方が安全。 |
| `internal/monitor/worker.go` | `translationLoop` | 15 | 6 | reconnect と通常翻訳の分岐、context timeout、応答生成の順序が契約。分割すると worker 終了・応答順が読みにくくなる。 |
| `internal/monitor/worker.go` | `translateSegment` | 15 | 15 | 取消確認、memo、cache、権限確認、HTTP、検証、cache 書込の順序が安全契約。順序を分断しない。 |
| `internal/protection/protect.go` | `recordBlock` | 15 | 13 | Markdown block の分類と範囲記録を 1 か所に保つ。 |
| `internal/transcript/catalog.go` | `scanCodexTitleHead` | 15 | 8 | 256 KiB / 1024 行の境界、session_meta の halt、タイトル早期 return を維持。 |
| `internal/transcript/extract.go` | `validate` | 15 | 15 | allowlist の検証順序（type → flags → session → uuid → payload → role → synthetic → toolUseResult）が安全性の契約。 |
| `internal/tui/picker_view.go` | `pickerLayout` | 15 | 16 | 高さ配分の算術を 1 か所に保つ。分割すると端末高さごとの境界条件が分散する。 |

## 6. 変更ファイル

```text
A docs/superpowers/plans/2026-11-29-issue9-refactor.md
A docs/superpowers/plans/2026-11-29-issue9-report.md
M internal/cache/cache.go
M internal/cli/args.go
M internal/config/config.go
A internal/monitor/history.go
A internal/monitor/loop.go
M internal/monitor/monitor.go
A internal/monitor/poll.go
A internal/monitor/session.go
A internal/monitor/translation.go
A internal/monitor/worker.go
M internal/protection/spans.go
M internal/transcript/catalog.go
M internal/transcript/discover.go
M internal/transcript/extract.go
M internal/transcript/reader.go
M internal/tui/app.go
M internal/tui/markup.go
M internal/tui/picker.go
A internal/tui/picker_labels.go
A internal/tui/picker_view.go
A internal/tui/view.go
```

既存テストの期待値は変更していない。テストは追加していない。理由は、今回の変更が既存の characterization test、互換 fixture、race/fuzz、PTY で回帰を検出できる範囲のリファクタリングであり、テスト数を増やすこと自体を目的としないためである。

## 7. 受入条件別の検証

| 受入条件 | 結果 | 根拠 |
|---|---|---|
| 変更前後の複雑度・ファイル構成を同一条件で測定し、方法と結果を報告 | PASS | 本レポート §1〜§5。Before/After とも Omen 5.1.0、同一スコープ、同一集計。 |
| `monitor.go` の責務集中を解消し、イベントループの状態所有を維持 | PASS | 1329 行 → 310 行。状態は引き続き `Monitor` と単一 `loop()` が所有。新規 goroutine・状態所有者なし。 |
| 高複雑度箇所の改善で理解・変更・検証が容易になる。残す箇所には理由 | PASS | 最大 56 → 15、p95 17 → 12、>15 が 20 → 0。残存 15 は §5 に理由を記載。 |
| 無意味な抽象化、重複、依存増加がない | PASS | 新規 interface・package・依存なし。2 行以下の関数は 24 → 24。 |
| 既存の機能・CLI・永続データ・セキュリティ境界に意図しない変更がない | PASS | 既存 Go テスト 290 件、Python テスト 219 件、互換 golden、PTY が成功。 |
| 既存テスト、race、静的解析、脆弱性、フォーマット、CGO=0 ビルド、CI が成功 | PASS | §8 のローカル結果と GitHub Actions（PR #15）。 |
| #6/#7 との重複変更を避け、機能改善とリファクタリングを分離 | PASS | PR #11/#13 の選択機能・表示スタイルを変更せず、構造分離のみ。機能修正は含めない。 |

## 8. 品質検査・検証結果

実行環境: WSL2 Linux amd64、Go 1.27.4、golangci-lint 2.15.0、govulncheck v1.10.0。

| 検査 | 結果 |
|---|---|
| `mise run check`（`go vet` / `go test` / `golangci-lint`） | PASS（290 tests、0 issues） |
| `mise run race` | PASS（全 12 パッケージ） |
| `mise run fuzz` | PASS（5 target × 30s） |
| `mise run vuln` | PASS（No vulnerabilities found） |
| `mise run build` | PASS（CGO_ENABLED=0、linux/amd64） |
| `go mod verify` | PASS（all modules verified） |
| `golangci-lint fmt --diff` | PASS（差分なし） |
| `git diff --check` | PASS（差分なし） |
| `uv run pytest -q`（Python oracle） | PASS（219 passed） |
| `uv run python scripts/compat/oracle.py` vs `testdata/compat/golden.json` | PASS（完全一致） |
| `go test ./internal/compat` | PASS |
| PTY 描画・操作（40/60/80/120 セル、20 行） | PASS（原文・status・body 表示、`q` で終了コード 0） |
| PTY picker（80 セル） | PASS（選択見出し表示、`q` で終了コード 0） |
| PTY キー操作（`o` 原文切替、End、`q`） | PASS |
| GitHub Actions `test` / `race` / `build`（PR #15） | PASS（PR の最新 run） |

PTY は `github.com/creack/pty` 等の追加依存を入れず、Python の `pty` + `TIOCSWINSZ` で実行した。実端末での目視による CJK セル幅・リサイズの最終確認は NOT RUN（既存の描画単体テストと PTY で代替）。G26（実 Codex/Claude/PLaMo）は本 Issue の対象外であり、従来どおり NOT RUN。

## 8.1 独立レビュー

完了後に別コンテキストのレビューを実施した。レビューは差分の移動順序、副作用順序、早期 return、世代確認、エラー分類、検証順序、TUI の衝突ラベルを確認し、さらに一時コピー上で Base 実装との差分テスト（CLI 引数列、設定、タイトル境界、TUI ラベル）を実行した。判定は「Ready to merge: Yes」で、Critical / Important の指摘はなかった。

Minor 指摘のうち次の 5 件を修正した。

- `internal/tui/app.go` の package コメント復元
- `pickerLayout` の高さ配分コメント復元
- `joinFitting` の入力スライス破壊を避ける割当
- `parseCommandAfterSeparator` の到達不能条件削除
- `nextTitleRecord` の `(*lines)++` への表記統一

追加の characterization test は追加していない。既存 barrier/race/compat テストとレビューの差分テストで、今回の抽出による回帰がないことを確認した。

## 9. 未実施項目・残存リスク

- 実端末での目視確認（フォント依存の CJK 幅、リサイズ時の見た目）は NOT RUN。PTY と既存の幅テストで代替した。
- 実 Codex / Claude / PLaMo サーバーを用いた end-to-end は NOT RUN（Issue #9 の対象外、既存 G26 の残存リスク）。
- Monitor の全 interleaving を網羅する新しい barrier テストは追加していない。既存の barrier/race テストと race detector で確認した範囲に留まる。
- Omen の cognitive complexity は Omen 5.1.0 の実装値であり、SonarQube 等の別実装と完全一致する保証はない。Before/After は同一ツール・同一設定で比較している。
- ファイル分離によりパッケージ合計行数は増えた。最大ファイル行数と関数複雑度の改善とは別指標として評価している。

## 10. コミット

```text
135dbbd refactor(monitor): split event loop responsibilities
7e5b90a refactor(tui): split picker, viewer and message handling
a65fdd9 refactor(cli,config): separate parsing and validation stages
799ce3b refactor(transcript): split bounded scan and title phases
51b8464 refactor(protection,cache): extract scan and init stages
3133a70 style(monitor): apply gofumpt spacing
428f25f style: apply gofumpt
5d3bca2 refactor(transcript): keep title scan streaming
779b70d refactor: address review comments
```
