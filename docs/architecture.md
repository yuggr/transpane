# 現行実装の技術概要

この文書は、現行 Go 版 Transpane のパッケージ構成、データフロー、状態所有、安全境界を説明する。
初期設計の意図と互換性方針は [Go 移植設計書](superpowers/specs/transpane-go-migration-design-v1.0.md)、セッション選択画面の設計は [Session Picker 設計書](superpowers/specs/2026-11-28-session-picker-design.md) を参照する。
開発手順は [開発者ガイド](development.md)、保守性検査の運用は [保守性 Quality Gate](quality-gate.md) を参照する。

## 製品の目的と対象外

Transpane は、既存の Codex CLI および Claude Code CLI が出力する JSONL transcript を読み取り専用で監視し、許可されたメッセージを表示するとともに、ユーザー入力以外の英語テキスト（assistant 応答および Codex の `Plan`）をローカルの PLaMo 3 Translate サーバー（OpenAI 互換 HTTP API）で翻訳して表示する独立 TUI と診断 CLI である。

主な対象外は以下のとおり（詳細は [Go 移植設計書](superpowers/specs/transpane-go-migration-design-v1.0.md) §1.2 および [README.md](../README.md) を参照）。

- Codex / Claude Code 本体の改造、PTY/ANSI の書き換え、入力翻訳、翻訳結果の書き戻し
- クラウド API への fallback、翻訳サーバーの起動・管理、複数セッションの同時監視
- thinking・tool 入出力・subagent 内部通信・内部 wrapper の表示や翻訳
- 承認や破壊的操作の代行（判断は必ず元の CLI 側の原文で行う）

### Go 移植設計書からの実装差分

現行 `main` では、2026-11-26 時点の Go 移植設計書に対して、後続 Issue による以下の仕様拡張が反映されている。

- **#6（セッション選択の識別性改善）**: `internal/transcript/catalog.go` と `internal/tui/picker*.go` を追加し、有界キャッシュ付きのタイトル解決、2 行表示、インクリメンタル検索、詳細画面、重複 ID のパス識別子表示を実装した。
- **#7（会話表示の視認性改善）**: `internal/tui/styles.go` と `internal/tui/markup.go` で余白・ヘッダー装飾・コードブロック保護付きのインラインコード強調・上下バー・`NO_COLOR` 対応を実装した。
- **#12（多言語 `target_lang` 対応と v2 キャッシュキー）**: `internal/config/languages.go` で PLaMo 3 Translate の 52 非英語ターゲット言語コードを追加し、`TranslationPolicyVersion` を `2` へ上げた。`internal/cache/key.go` は旧 Python 互換 JSON 配列 SHA-256（v1）から、8 フィールド長前置（`<len>:<bytes>\x00`）SHA-256（v2）へ移行した。SQLite スキーマは不変で、既存の v1 行を削除せず共存させる。
- **#14（翻訳失敗理由の細分化）**: API/通信異常（`translate.ErrorKind`）と翻訳本文の検証違反（`protection.Violation`）を分離し、`monitor.View.ErrorLabels` 経由で TUI ヘッダーに理由を表示する。
- **#18（depguard 許可リスト方式）**: `.golangci.yml` の依存境界ルールを許可リスト方式へ簡素化した。

## パッケージ構成と依存方向

本番コードは `cmd/transpane` と `internal/` 配下の 9 パッケージで構成する。
依存方向は一方向であり、`.golangci.yml` の `depguard` 許可リストで機械検証する（追加ルールと更新手順は [保守性 Quality Gate](quality-gate.md) §3 を参照）。

```mermaid
flowchart LR
  cmd["cmd/transpane"] --> cli["internal/cli"]
  cmd --> tui["internal/tui"]
  cmd --> dc
  cli --> transcript["internal/transcript"]
  cli --> cache["internal/cache"]
  cli --> translate["internal/translate"]
  tui --> monitor["internal/monitor"]
  tui --> transcript
  monitor --> transcript
  monitor --> protection["internal/protection"]
  monitor --> cache
  monitor --> translate
  transcript --> protection
  transcript --> dc["internal/domain & internal/config"]
  protection --> dc
  cache --> dc
  translate --> dc
  monitor --> dc
  tui --> dc
  cli --> dc
```

`cmd/transpane/main.go` が `tui.Run` を `cli.TUIStarter` として `cli.Main` に注入する構成のため、`internal/cli` は `internal/tui` を直接 import しない。

| パッケージ | 主な責務 |
|---|---|
| `cmd/transpane` | signal context（`SIGINT`/`SIGTERM`）の生成、`tui.Run` の注入、`os.Exit` |
| `internal/cli` | argparse 互換の引数解析、`--version`、`doctor` / `sessions` / `inspect`、TUI 起動 |
| `internal/config` | 厳格 TOML 読込、環境変数解決、52 言語 `target_lang` / `form` 検証、IP 許可リストによる `base_url` 検証、各種上限・タイムアウト定数 |
| `internal/domain` | `Provider`、`MessageKind`、`TranslationState`、`Message`、`SessionKey`、`MessageKey`、`TaskRef`、`IndexEntry`、`SessionInfo`、`MakeRevision`、`FormatTimestamp` |
| `internal/transcript` | Codex / Claude Code の discovery、`Catalog`（メタデータ・タイトルキャッシュ）、allowlist 抽出、byte offset ベースの増分 `Reader` と `lineSplitter` |
| `internal/protection` | goldmark AST による翻訳対象ブロック選別、秘密情報検出・マスク、インライン保護マーカー置換、1000 code point 分割、翻訳結果の検証（`Violation`）とマーカー復元 |
| `internal/cache` | `modernc.org/sqlite` による単一接続・非修復 SQLite キャッシュ、0700/0600 権限検査、v2 length-prefixed SHA-256 キー生成 |
| `internal/translate` | `net/http` による `GET /v1/models` と `POST /v1/chat/completions`、タイムアウト・サイズ・UTF-8・`finish_reason` 検証、`ErrorKind` 分類（状態を持たない） |
| `internal/monitor` | 単一イベントループによる全可変状態の所有、`readerLoop` / `translationLoop`、優先度 `Scheduler`、世代・revision 管理、履歴読戻し、再構築、不変スナップショット配信 |
| `internal/tui` | Bubble Tea v2 モデル（`App`）、セッション選択画面（`picker`）、viewport・折返し・コード強調・`NO_COLOR`・スクロール anchor 復元、表示サニタイズ |
| `internal/compat` / `internal/deps` | テスト専用パッケージ。静的 golden（`testdata/compat/`）による互換性回帰テストと主要外部依存のスモークテスト |

## Transcript の発見・抽出・増分読み取り

`internal/transcript` はすべてのファイルを読み取り専用で開き、symlink と許可 root 外のパスを拒否する（`os.Lstat` と `filepath.EvalSymlinks` による containment 検査）。

### Discovery と Catalog

- **Codex** (`DiscoverCodex` / `discover.go`): `<CODEX_HOME>/sessions` 配下を辞書順で走査し、`rollout-*.jsonl` の通常ファイルのみを対象とする。`archived_sessions` と symlink は除外する。先頭 1 MiB（`MetaReadLimit`）から最初の `session_meta` の `payload.id` を読み、親セッションが存在する子セッションは一覧から除外し、親が見つからない子セッションだけ `子セッション(親不明)` として残す。
- **Claude Code** (`DiscoverClaude` / `discover.go`): `<CLAUDE_CONFIG_DIR>/projects/<project>/<uuid>.jsonl` の直下通常ファイルのみを非再帰で走査し、`subagents/` や `sessions-index.json` 等は読まない。先頭 1 MiB 内で最初の適格な `user` / `assistant` 行の `sessionId` がファイル stem と一致し、`isSidechain` が未指定または `false` であることでセッション ID を確定する。
- **一意選択とフィルタ** (`SelectSession` / `SessionsForCwd`): `--session` は `codex:<id>` / `claude:<id>` 接頭辞または一意な raw ID を解決し、重複や `--source` との矛盾はエラーとする。`--cwd` は `NormalizeCwd` 後の完全一致で絞る。
- **対話用 `Catalog`** (`catalog.go`): TUI の 2 秒周期リフレッシュ向けに、ファイル単位のメタデータとタイトルを `(size, nanosecond mtime, os.SameFile)` でキャッシュする。除外・不正ログの負の結果も保持し、通常ファイルでなくなった場合だけ破棄する。タイトル解決は先頭 256 KiB（`TitleReadLimit`）・最大 1024 行（`TitleMaxLines`）・Claude 末尾 64 KiB（`TitleTailLimit`）・80 runes 上限（`TitlePreviewRunes`）に制限し、Claude は最新の有効な `ai-title` を優先して先頭 user メッセージへフォールバックする。Codex/Claude とも `Reader` と同じ停止条件（`history_mode` 未対応・ID 不一致）を適用し、出力前に `protection.RedactSecrets` で秘密情報を `***` へマスクする。

### Allowlist 抽出

- **Codex** (`Extractor` / `extract.go`): `history_mode` は `legacy`（省略・空含む）と `paginated` のみ許可し、未知値は監視停止する。`type == "event_msg"` のみ受け入れ、`item_completed` の `Plan`、`paginated` の `UserMessage` / `AgentMessage`、`legacy` の `user_message` / `agent_message` を抽出する。`phase` から `commentary`（進捗報告）・`final_answer`（最終回答）・既定 `assistant`（応答）を分類する。
- **Claude Code** (`ClaudeExtractor` / `extract.go`): `type` が `user` / `assistant` で `sessionId == ThreadID`、`uuid` 非空、`message.role == type` の行のみ対象とする。`isSidechain` / `isMeta` / `isCompactSummary` / `isVisibleInTranscriptOnly` / `isApiErrorMessage` が非 false、`message.model == "<synthetic>"`、`toolUseResult` 付き user 入力、`claudeInternalTags`（`<system-reminder>` 等）を含む本文は除外する。content 配列は `text` ブロックのみ結合し、assistant の `thinking` / `redacted_thinking` / `tool_use` および user の `image` 以外の未知ブロック種別を含むレコードは保守的に除外する。進捗報告と最終回答は区別せず `assistant`（応答）とする。

### 増分読み取りと履歴取得

`Reader`（`reader.go`）と `lineSplitter`（`splitter.go`）が JSONL の読み取りを担当する。

- **行境界と厳格デコード**: `lineSplitter` は改行終端を待って行を切り出し、byte offset を追跡する。`MaxLineBytes`（8 MiB）を超える行はメモリを膨らませず読み飛ばし、`OversizedLines` を加算する。各行は `DecodeObject` で厳格 UTF-8 かつ末尾ゴミのない単一 JSON オブジェクトであることを検証する。
- **全件索引 (`ScanAll`)**: 1 MiB チャンク（`InitialScanChunkBytes`）で全件を走査し、`domain.IndexEntry`（`ID`, `Revision`, `Start`, `End`, `Timestamp`, `Kind`）を構築する。Claude では同一 `uuid` を重複させず、revision が変化した場合のみ既存位置を差し替える。
- **増分監視 (`Poll`)**: 1 回あたり最大 1 MiB（`MaxPollBytes`）を読み取る。読み取り前に symlink / root 外（`Denied`）、ファイル消失（`Missing`）、`os.SameFile` 不一致またはファイル縮小（`Rebuilt`）を検査する。
- **履歴読戻し (`ReadMessages`)**: 索引の `[Start, End)` へ seek して再抽出し、`ID` と `Revision`（SHA-256）の一致を検証する。1 件でも不一致なら `ReadError{Reason: "index_mismatch"}` を返し、本文を表示・送信しない。

## Monitor のイベントループ・状態所有・並行契約

`internal/monitor` は 3 つの goroutine で構成し、可変状態の所有者を単一イベントループ（`loop()`）へ固定する。

```mermaid
flowchart TB
  TUI["internal/tui (App)<br/>キー・サイズ入力 / 不変 snapshot 表示"]
  Loop["Monitor.loop()<br/>唯一の可変状態所有者 + Scheduler"]
  ReaderW["Monitor.readerLoop()<br/>単一ファイル読取 worker"]
  TransW["Monitor.translationLoop()<br/>単一 HTTP/Cache worker + memo"]
  FS[("Transcript JSONL<br/>(読み取り専用)")]
  DB[("SQLite Cache<br/>(0700/0600)")]
  HTTP["Local PLaMo HTTP<br/>(/v1/models, /v1/chat/completions)"]

  TUI -- "Switch / Retry / AddHistory / Close" --> Loop
  Loop -- "Listener (deep-copy View / Status)" --> TUI
  Loop -- "scan / read / poll" --> ReaderW
  ReaderW -- "readerResponse" --> Loop
  ReaderW --> FS
  Loop -- "translationTask (1 in-flight)" --> TransW
  TransW -- "requestPermission (送信直前確認)" --> Loop
  TransW -- "translationResponse (+ cacheStatus)" --> Loop
  TransW --> DB
  TransW --> HTTP
```

### 状態所有とスナップショット

- `Monitor` の状態遷移は `idle` / `loading` / `watching` / `rebuilding` / `stopped` の 5 値。
- `generation`, `session`, `entries`, `positions`, `views`, `order`, `scheduler`, `paused`, `connection`, `cacheStatus`, `historyPending` はすべて `loop()` のみが読み書きする。
- `Listener`（`Reset` / `Added` / `Prepended` / `Updated` / `Status`）へ渡す `View` は `cloneView` で全マップをディープコピーする。`Views()` / `Session()` も `snapshotMu` 保護下のコピーを返す。

### Scheduler と単一 worker の契約

- `Scheduler`（`scheduler.go`）は優先度ヒープと `deferred` FIFO キューを持つ。優先度は新着・再試行 `0`、初期表示（末尾 50 件を新しい順）`1`、履歴追加（過去 50 件）`2` で、同一優先度は連番 `Sequence` の FIFO となる。
- 同時 in-flight ジョブは最大 1 件、アクティブ上限（queued + in-flight）は `MaxPendingJobs`（32 件）。超過分は `deferred` に保持し、空き次第昇格させる。
- 複数セグメントを持つ unit は 1 セグメント完了ごとに `Scheduler.Complete(job, true)` でヒープへ戻し、高優先度の新着や再試行が割り込めるようにする。

### 世代・revision・取消・再構築・停止・終了

- **世代管理 (`generation`)**: セッション切替（`Switch`）、再構築（`rebuild`）、監視停止（`stop`）のたびに `generation` をインクリメントし、`currentGeneration` を更新して `Scheduler.CancelGeneration` と `genCancel()` を実行する。旧世代の `readerResponse` と再接続応答は破棄し、旧世代・取消済みジョブの `translationResponse` も翻訳結果・UI・pause・接続状態へは適用しない（セッション非依存の共有状態である `cacheStatus` のみ反映し、in-flight 枠を解放する）。
- **revision 取消**: 同一 `MessageKey` の内容が更新された場合、`cancelRevisionJobs` で旧 revision の queued / deferred / in-flight ジョブだけを取り消す。内容が A → B → A と戻っても `job.cancelled()` チェックにより旧ジョブの結果は適用しない。
- **送信直前許可 (`requestPermission`)**: `translationLoop` はメモリ `memo` と SQLite cache を確認した後、HTTP 送信の直前に `loop()` へ同期問い合わせを行い、pause・切替・取消済みジョブの HTTP 送信を防ぐ。
- **再構築と停止**: `Poll` の `Rebuilt` や `ReadMessages` の `index_mismatch`（初回）では `rebuild` で全件再走査する。再構築中に再び `index_mismatch` が起きた場合、または `Denied` / `ThreadChanged` / `UnsupportedMode` を検出した場合は `stop` で監視を停止する。停止後は `r` / `h` で自動再開せず、`s` による明示的なセッション再選択のみで復旧する。
- **履歴要求 (`historyPending`)**: `watching` 中に `readerBusy` なら `historyPending` を加算して保持し、進行中の `poll` / `read` 完了後に `maybeStartHistory()` で履歴 50 件を読み出す。履歴読出し中の `missing` / `read` は表示を維持したまま注記を出し、`denied` / `halted` / `unsupported` は表示を維持して監視停止する。
- **pause と再接続**: `connect` / `timeout` / HTTP 5xx を観測すると `paused = true` に移行し、新規 HTTP 送信を止める。`paused` はセッション切替でも解除せず、`r`（`Retry`）による `GET /v1/models` 成功時のみ解除し、失敗済み unit を優先度 0 で再投入する。
- **終了契約 (`Close`)**: `closeRequest` または親 `ctx` キャンセルで `loop()` を抜け、`shutdown()` が `genCancel()` → `cancel()` → `workers.Wait()` → `client.Close()` → `cache.Close()` の順に完了してから `m.done` を閉じる。

## 翻訳処理の流れ

表示対象は allowlist で抽出した全メッセージ種別（`user`、`commentary`、`final`、`plan`、`assistant`）であり、翻訳対象はそのうち `MessageKindUser`（ユーザー入力）を除く種別（Codex の `commentary` / `final` / `plan` / `assistant`、および Claude Code の `assistant`）である。`MessageKindUser` は `TranslationStateSkipped` として原文表示のみ行い、翻訳サーバーへ送信しない（`internal/monitor/translation.go`、`internal/monitor/view.go`）。

```mermaid
flowchart LR
  Orig["翻訳対象メッセージ原文<br/>(user 以外: commentary / final / plan / assistant)"] --> Protect["protection.ProtectDocument<br/>AST選別・除外判定・@@CJn@@保護・1000文字分割"]
  Protect -- "対象外/除外" --> Fallback["原文維持 (skipped / partial)"]
  Protect -- "Segment" --> Memo["worker memo / SQLite cache<br/>v2 SHA-256 + Validate再確認"]
  Memo -- "hit" --> Assemble["セグメント結合・RestoreMarkers"]
  Memo -- "miss + 送信許可" --> HTTP["translate.Client<br/>POST /v1/chat/completions"]
  HTTP -- "ErrorKind" --> Fail["原文維持 + ErrorLabels<br/>(connect/timeout/5xx は paused)"]
  HTTP -- "2xx + stop" --> Val["protection.ValidateSegmentTranslation"]
  Val -- "Violation" --> Fail
  Val -- "ViolationNone" --> Store["memo + SQLite Put"] --> Assemble
  Assemble -- "復元成功" --> View["ProtectedDoc.Render で部分/全体反映"]
  Assemble -- "復元失敗" --> Fallback
```

1. **ブロック選別と保護 (`internal/protection`)**: goldmark（Table 拡張有効）の AST から、1 行のトップレベル段落・入れ子のないリスト項目・1 段引用・ATX 見出しだけを `Unit` として切り出す。`classifySkip` で秘密情報・日本語含有・ASCII 英字なし・コマンド行（`$ `）・構造化データ・コードフェンスを除外する。残る本文のインラインコード、リンク、URL、パス、ファイル名、識別子、CLI オプション、バージョン表記を `@@CJ0@@` 形式のマーカーへ置換する（原文に `@@CJ` が含まれる場合は保守的除外）。1000 Unicode code point（`MaxSegmentChars`）を超える場合は `SplitProtected` がマーカーを分断せず文・空白境界で分割し、安全に分割できない場合は保守的除外とする。
2. **キャッシュ照会 (`worker.go`, `internal/cache`)**: worker 内のインメモリ `memo` と SQLite キャッシュを v2 キーで照会する。ヒットした値もそのまま信用せず `ValidateSegmentTranslation` を再検証する。
3. **HTTP 翻訳 (`internal/translate`)**: `POST /v1/chat/completions`（`stream: false`）へ 1 件の system プロンプト（`[plamo-translate]\nsource_lang=en\ntarget_lang=<target>`、および `target_lang == "ja"` のときのみ `form=<form>`）と 1 セグメントの user 本文だけを送信する。応答は最大 4 MiB、有効 UTF-8、単一 JSON、`choices[0].finish_reason == "stop"`、非空文字列 `choices[0].message.content` を必須とする。
4. **検証と失敗理由の分離**: 正常な HTTP 応答本文を `ValidateSegmentTranslation` が `empty` → `newline` → `control` → `marker_unknown` / `marker_duplicate` / `marker_missing` / `marker_order` → `structure` の固定順で検証する。通信・API 側の失敗は `translate.ErrorKind`、翻訳結果の検証違反は `protection.Violation` として `View.ErrorLabels` へ記録し、自動再試行は行わず原文を維持する。
5. **保存と復元**: 検証通過時のみ `memo` と SQLite へ保存する（`created_at` は UTC RFC3339）。表示時は `ProtectedDoc.Render` が `RestoreMarkers` で全マーカーの 1 回出現・順序一致・未知マーカー不在を再確認したうえで原文の接頭辞・接尾辞付きで差し替える。

## 設定・キャッシュ・識別子・安全境界

- **設定と環境変数 (`internal/config`)**: 参照する環境変数は `CODEX_HOME`、`CLAUDE_CONFIG_DIR`、`XDG_CONFIG_HOME`、`XDG_CACHE_HOME` の 4 つだけ（`NO_COLOR` は `internal/tui` の配色無効化のみで使用）。TOML は `[translation]` 配下の `base_url`、`model`（必須）、`target_lang`（既定 `ja`、52 非英語小文字コード許可、`en`/`auto`/未知値拒否）、`form`（`target_lang == "ja"` のときのみ `polite`/`plain` 許可）の 4 キー以外をすべてエラーとする。
- **ローカル HTTP 境界 (`internal/config/url.go`, `internal/translate/client.go`)**: `ValidateBaseURL` は `http://`・IP リテラル（loopback または RFC1918 のみ。ホスト名、userinfo、query、fragment、zone、IPv4-mapped IPv6、公開 IP を拒否）・パス `/v1` のみを許可する。`translate.Client` は `Proxy: nil`、redirect 拒否（`http.ErrUseLastResponse`）、connect 3 秒・read idle 60 秒・total 90 秒を適用する。
- **SQLite キャッシュ境界 (`internal/cache`)**: `${XDG_CACHE_HOME:-~/.cache}/transpane/translations.sqlite3` を `modernc.org/sqlite` の単一接続（`MaxOpenConns(1)`、`busy_timeout(500)`、percent-encoded file URI）で扱う。ディレクトリ `0700`・DB `0600` を要求し、既存の過広権限・symlink・ロック・破損は自動変更・削除・修復せずキャッシュを無効化してメモリ動作へ切り替える。実行中の障害は `translationResponse.cacheStatus` 経由で `Monitor` と TUI ステータスへ反映する。キャッシュキーには provider を含めないため、同一の保護済み英文は Codex と Claude Code で共有される。
- **識別子 (`internal/domain`)**: セッションは `SessionKey{Provider, ID, Path}`、メッセージは `MessageKey{ThreadID, ID}`、翻訳タスクは `TaskRef{Session, Generation, Message, Revision, UnitID}` で識別する。`Revision` は原文の SHA-256 である。
- **原ログ読み取り専用と非出力境界**: `CODEX_HOME` / `CLAUDE_CONFIG_DIR` 配下へ作成・書換え・削除・chmod を行わない。`doctor` / `sessions` / `inspect` とエラー表示に本文・訳文・HTTP body・トークンを出さない。transcript 由来のメタデータや本文は、CLI では `printable()`、TUI では `SanitizeForDisplay()` で ANSI/OSC・制御文字を除去してから出力する。

## TUI の責務

`internal/tui` は Bubble Tea v2（`App`）で表示とキー入力のみを担い、HTTP 通信や SQLite へは直接触れない。

- **Monitor 接続と終了安全性 (`app.go`)**: `App` は `monitor.Listener` を実装し、サイズ 256 の `messages` チャネルへ非同期にイベントを受ける。`Run()` は `program.Run()` 終了後に `cancel()` でイベント配送を止めてから `monitor.Close()` を呼び、送信ブロックによるデッドロックを防ぐ。
- **セッション選択 (`picker.go`, `picker_view.go`, `picker_labels.go`)**: `session == nil || picker != nil` の間だけ 2 秒 tick で `transcript.Catalog.Discover` を非重複（`discovering` `atomic.Bool`）実行する。選択位置はインデックスではなく `SessionKey` を正本として維持し、検索（`/`）を空に戻すと検索前の選択（`restoreKey`）へ復帰する。同名ディレクトリや重複 raw ID は `projectLabels`・`idLabels`・`pathDiscriminators`（幅超過時は SHA-256 ベースの `#<fingerprint>`）で段階的に区別し、`d` で詳細画面を表示する。
- **描画・折返し・コード強調 (`view.go`, `styles.go`, `markup.go`, `sanitize.go`)**: 表示直前に `SanitizeForDisplay` で制御シーケンスを除去し、タブを 4 桁展開する。`markdownCodeLines`（goldmark）でコードブロック行を判定して保護したうえで、通常行のインラインコードを `highlightInlineCode` で強調し、`ansi.Wrap` による折返し後に `closeStylePerLine` で行ごとに SGR リセットを閉じ直す。折返し・装飾は表示専用で、原文・キャッシュ・HTTP 送信本文を変更しない。`NO_COLOR` 設定時は色パレットを使わず太字・下線のみで描画する。
- **読書位置 anchor (`view.go`)**: `buildContent()` が各メッセージの描画行範囲 `messageRange{start, end, key}` を記録する。`autoScroll` が OFF（過去を閲覧中）の状態で翻訳更新・履歴追加・リサイズが起きても、`topAnchor()` と `restoreAnchor()` で先頭表示メッセージと行内オフセットを維持する。

## 変更時の参照マップ

| 変更したい領域 | 主な実装ファイル | 主なテスト・関連文書 |
|---|---|---|
| CLI 引数・診断・終了コード | `cmd/transpane/main.go`, `internal/cli/{cli,args,doctor,list}.go` | `internal/cli/cli_test.go` |
| 設定・言語許可リスト・URL 検証 | `internal/config/{config,languages,url}.go` | `internal/config/{config,url}_test.go` |
| 共通データ型・状態ラベル | `internal/domain/types.go` | `internal/domain/types_test.go` |
| Discovery・タイトル・増分読取 | `internal/transcript/{discover,catalog,extract,reader,splitter}.go` | `internal/transcript/{discover,catalog,extract,reader,fuzz}_test.go`, `internal/compat/compat_test.go`, [Session Picker 設計書](superpowers/specs/2026-11-28-session-picker-design.md) |
| Markdown 保護・分割・検証・秘密検出 | `internal/protection/{protect,spans,split,validate}.go` | `internal/protection/{protect,validate,backtrack,unicode,fuzz}_test.go`, `internal/compat/compat_test.go` |
| SQLite キャッシュ・v2 キー | `internal/cache/{cache,key}.go` | `internal/cache/{cache,key}_test.go`, `internal/compat/compat_test.go` |
| PLaMo HTTP クライアント・失敗分類 | `internal/translate/{client,errors}.go` | `internal/translate/client_test.go` |
| 状態所有・スケジューリング・世代管理 | `internal/monitor/{monitor,loop,session,poll,history,translation,worker,scheduler,status,view}.go` | `internal/monitor/{monitor,barrier,scheduler}_test.go` |
| TUI 表示・折返し・Picker | `internal/tui/{app,view,styles,markup,sanitize,picker,picker_view,picker_labels}.go` | `internal/tui/{tui,picker,style_render,wrap_render,markup}_test.go`, [Session Picker 設計書](superpowers/specs/2026-11-28-session-picker-design.md) |
| 品質ゲート・CI・依存境界 | `.golangci.yml`, `.golangci-advisory.yml`, `mise.toml`, `.github/workflows/check.yml`, `scripts/quality/*` | [保守性 Quality Gate](quality-gate.md), [AGENTS.md](../AGENTS.md) |
