# transpane

Codex CLI / Claude Code のセッションログを読み取り専用で監視し、英語の応答をローカルの PLaMo 翻訳サーバーで翻訳表示する独立 TUI（＋診断 CLI）です。既定の翻訳先は日本語（`ja`）で、PLaMo 3 Translate が対応する非英語 52 言語を指定できます。

## 特徴

- **CLI 本体を変更しない**: Codex / Claude Code の改造、PTY/ANSI の書き換え、入力翻訳、翻訳結果の書き戻しは行いません。
- **読み取り専用監視**: Codex の rollout JSONL と Claude Code の project transcript JSONL を読み取り専用で監視します。
- **単一バイナリ**: Go 製の静的リンク実行ファイル（Linux amd64）です。実行時に Go / Python / uv は不要です。
- **原文先行表示**: 原文を先に表示し、翻訳が完了した段落だけを翻訳結果へ更新します。
- **ローカル HTTP のみ**: 翻訳先はローカルの OpenAI 互換 HTTP サーバーに限定します。クラウド API への fallback はありません。
- **参考表示に徹する**: 承認や破壊的操作の判断は、必ず各 CLI 側の原文で行ってください。

## 画面例

以下は現行 Go 版（セッション選択画面の 2 行表示・検索・詳細表示、会話画面のヘッダー・余白・コード強調・上下バー）の合成データによる表示例です。

### 会話画面

```text
Codex / 01a1e80f… | PLaMo: 接続成功 | en→ja | 待ち: 0 | 最終更新: 14:22:10
 14:20:05  あなた
   キャッシュキーの変更理由を確認して

 14:21:18  進捗報告
   internal/cache のテストを実行してキャッシュキーの仕様を確認しています。

 14:22:10  最終回答
   v2 キャッシュキーは target_lang を含むため、旧 v1 レコードとは分離されます。
s: セッション  o: 原文/翻訳  r: 再試行  h: 履歴追加  End: 最新  q: 終了
```

### セッション選択画面（`s`）

```text
セッションを選択
Codex / 01a1e80f… | PLaMo: 接続成功 | en→ja | 待ち: 0 | 最終更新: 14:22:10

> [Codex] Add retry handling to cache lookup
  demo-app | 12分前 | 01a1e80f…
  [CC] Investigate SQLite permission warning
  demo-app | 2時間前 | 7579c4bd…
  [CC] Update README quick start
  docs-site | 昨日 | 188f4be6…
↑↓:選択  Enter:決定  /:検索  d:詳細  Esc:閉じる  s:再検索
```

実際の端末ではヘッダー、インラインコード、上下バーに装飾が付きます。色表示を抑止する場合は `NO_COLOR=1` を設定してください。

## Quick Start

### 1. 対応環境

- **実行環境**: WSL2 上の Linux amd64（Windows ネイティブ、Linux arm64、macOS は未検証・未保証）
- **実行要件**: 単一の `transpane` 実行ファイルのみ（Go / Python / uv 不要）
- **対象 CLI**: 既存の Codex CLI（動作確認: `codex-cli 0.169.0`）または Claude Code CLI（動作確認: `2.1.285`）
- **ローカル翻訳サーバー**: OpenAI 互換 API（`GET /v1/models`、`POST /v1/chat/completions`）を提供するローカルの PLaMo 3 Translate 2B（例: LM Studio）。多言語指定と `form` 省略を使う場合は、更新済みの GGUF チャットテンプレート（2026-11-08 以降）を前提とします。
- **ソースビルド時の開発要件**: `git` と Go 1.27.4（`mise` 推奨）

### 2. ビルドとインストール

現時点で GitHub Releases に公開リリースはありません。CI の `check` ワークフローは確認用 artifact（`transpane-linux-amd64.tar.gz`、`SHA256SUMS`）を生成しますが、公開配布物ではないため、現時点の導入手順はソースビルドです。

```bash
git clone https://github.com/yuggr/transpane.git
cd transpane
mise install
mise run build
```

`mise` を使わない場合は、Go 1.27.4 で直接ビルドできます。

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/transpane ./cmd/transpane
```

インストール先ディレクトリを作成して配置し、`PATH` 上で Go 版が選ばれることを確認します。既存の Python 版実行ファイルがある場合は上書きせず、`command -v transpane` で選択される実体を確認してください。

```bash
mkdir -p "$HOME/.local/bin"
install -m 0755 ./dist/transpane "$HOME/.local/bin/transpane"
command -v transpane
transpane --version
```

`command -v transpane` が見つからない場合は、`~/.local/bin` を `PATH` に追加してください。

### 3. ローカル翻訳サーバーの準備とモデル ID の確認

LM Studio などでローカルの PLaMo 3 Translate 2B サーバーを起動し、返されるモデル ID を確認します。`transpane` はモデルを自動推測しません。

```bash
curl -s http://127.0.0.1:1234/v1/models
```

### 4. 最小設定ファイルの作成

設定ファイルは `${XDG_CONFIG_HOME:-~/.config}/transpane/config.toml` に置きます。確認したモデル ID を `model` に指定してください。

```bash
mkdir -p "${XDG_CONFIG_HOME:-$HOME/.config}/transpane"
cat <<'EOF' > "${XDG_CONFIG_HOME:-$HOME/.config}/transpane/config.toml"
[translation]
base_url = "http://127.0.0.1:1234/v1"
model = "plamo-3-translate-2b"
target_lang = "ja"  # 省略時は "ja"
form = "polite"     # polite | plain（target_lang = "ja" のみ）
EOF
```

### 5. 診断と起動

まず `doctor` で設定、セッションログ root、キャッシュ権限、`/v1/models` の接続とモデル ID の一致を確認します（翻訳本文は送信しません）。

```bash
transpane doctor
```

問題なければ TUI を起動します。

```bash
transpane
```

## 使い方

### 2 ペインでの利用例

左ペインで Codex CLI または Claude Code を通常どおり動かし、右ペインで `transpane` を並べて使います。

```bash
# 左ペイン
cd /path/to/project
codex          # または claude

# 右ペイン
transpane --cwd /path/to/project
# Claude Code のみに絞る場合
transpane --source claude --cwd /path/to/project
```

各 CLI の起動・入力・承認・終了操作は変わりません。`transpane` を終了・再起動しても CLI の実行は継続します。ビューアと CLI の間にプロセス親子関係や制御通信はありません。

### CLI コマンドと選択オプション

```bash
# 診断（翻訳本文は送信しない）
transpane doctor
transpane --source codex doctor
transpane --source claude doctor

# セッション一覧（本文は出さない。既定は Codex と Claude Code の両方）
transpane sessions
transpane --source claude sessions

# ログ形式とイベント件数の確認（本文は出さない）
transpane inspect --session <thread-id>
transpane --source claude inspect --session <session-id>

# TUI 起動
transpane                                 # 候補から選択
transpane --cwd /path/to/project          # cwd 完全一致で候補を絞る
transpane --source claude                 # Claude Code のみ
transpane --session codex:<thread-id>     # provider 付きの明示選択
transpane --session claude:<session-id>
```

- `--source` は `all`（既定）、`codex`、`claude` の 3 値です。`doctor` / `sessions` / `inspect` より前に指定します。
- `--cwd` と `--session` は排他です。`--cwd` は Linux 側の絶対正規化パスで完全一致します。
- セッション ID は provider をまたぐと重複し得るため、`codex:<id>` / `claude:<id>` の接頭辞で指定できます。raw ID が一意に解決できる場合だけ接頭辞を省略できます。`--source` と接頭辞の矛盾、未知 ID、重複 ID は終了コード 2 です。
- `doctor` の終了コードは成功 0、失敗 1、引数・設定不正 2 です。`--source all` では少なくとも一方の root が読めれば成功し、他方は警告になります。明示した provider の root が読めない場合は失敗です。Claude Code 未導入の環境でも Codex だけを利用できます。

### キー操作

#### 会話画面

| キー | 動作 |
|---|---|
| `s` | セッション選択画面を開く |
| `o` | 原文表示 / 翻訳表示を切り替える（翻訳処理は継続） |
| `r` | 失敗した翻訳の再試行、停止中のサーバー接続を再確認 |
| `h` | 直前の履歴 50 件を追加表示（表示分だけ翻訳） |
| `↑` / `↓`、`PgUp` / `PgDn`、マウスホイール | 会話をスクロール（過去を読んでいる間は新着で位置を動かさない） |
| `End` | 最新へ移動し、オートスクロールを再開 |
| `q` / `Ctrl+C` | ビューアだけ終了 |

#### セッション選択画面

| キー | 動作 |
|---|---|
| `↑` / `↓`、`k` / `j` | 候補の選択移動（詳細画面ではスクロール） |
| `Enter` | 選択中のセッションを表示 |
| `/` | インクリメンタル検索の開始 / 終了（タイトル・取得元・プロジェクト・cwd・ID・形式を対象） |
| `Backspace` / `Ctrl+U` | 検索クエリを 1 文字削除 / 全消去（検索中のみ） |
| `d` | 選択中セッションの詳細画面（タイトル・取得元・ID・cwd・ログパス・形式・最終更新）を切替 |
| `s` | セッション一覧を再検索 |
| `Esc` | セッション選択画面を閉じる |
| `q`（検索中以外）/ `Ctrl+C` | ビューアだけ終了 |

入力欄、承認ボタン、コマンド実行、外部リンク起動は実装していません。

### 表示と翻訳の状態

- 初期表示は末尾 50 件、`h` で 50 件ずつ過去を追加します。
- 表示状態は `待機` / `翻訳中` / `翻訳成功`（ラベル非表示） / `部分翻訳` / `翻訳失敗` です。
- `翻訳失敗` は原文を維持し、API 応答の異常（形式不正・応答サイズ超過・文字コード不正・空応答・応答未完了）と翻訳結果の検証違反（マーカー欠落・重複・未知・順序不一致・改行混入・制御文字混入・構造変化）を区別して表示します。
- 自動再試行はしません。`r` で失敗部分だけを再送します。サーバー利用不能（接続失敗・timeout・5xx）時は未送信分を保持して停止し、`r` による再接続成功後に再開します。
- 監視停止（セッション ID 不一致、許可外パス、再構築失敗）後は `r` / `h` で自動復帰しません。`s` でセッションを選び直した場合だけ復旧します。
- テキストは端末幅で折り返します（表示専用で原文・翻訳・キャッシュは変更しません）。アラビア語などの RTL テキストの視覚的な語順は端末依存で、実 RTL 端末での表示は未検証です。

## 設定とトラブルシューティング

### 設定項目

設定ファイルは `${XDG_CONFIG_HOME:-~/.config}/transpane/config.toml` です。許可される項目は `[translation]` 配下の 4 つだけで、不明な項目は設定エラーになります。翻訳設定は Codex と Claude Code で共通です。

- `base_url`: 既定 `"http://127.0.0.1:1234/v1"`。ローカル HTTP の IP リテラルとパス `/v1` のみ許可。
- `model`: 必須。`/v1/models` が返すモデル ID をそのまま指定。
- `target_lang`: 省略時 `"ja"`。`source_lang` は `en` 固定のため、[PLaMo 3 Translate 公式の 53 言語表](https://huggingface.co/pfnet/plamo-3-translate-2b-GGUF#supported-languages) から `en` を除いた 52 個の小文字言語コード（`ja`, `ko`, `zh-hans`, `zh-hant`, `de`, `fr` 等）を受け入れます。`en`、`auto`、大文字表記（例: `JA`, `zh-CN`）、空文字、未対応コードは設定エラーです。
- `form`: `polite` または `plain`。`target_lang = "ja"` 専用です（`ja` 省略時は `polite`）。日本語以外の `target_lang` と併用すると設定エラーになります。

日本語以外へ翻訳する設定例（`form` 行は書きません）:

```toml
[translation]
base_url = "http://127.0.0.1:1234/v1"
model = "plamo-3-translate-2b"
target_lang = "ko"
```

### 環境変数

- 設定・パス解決で参照する環境変数は `CODEX_HOME`（既定 `~/.codex`）、`CLAUDE_CONFIG_DIR`（既定 `~/.claude`）、`XDG_CONFIG_HOME`（既定 `~/.config`）、`XDG_CACHE_HOME`（既定 `~/.cache`）の 4 つだけです。
- TUI の色表示抑止のため `NO_COLOR` を参照します。
- HTTP プロキシ環境変数（`HTTP_PROXY` 等）は無視します。
- Codex の `auth.json`、Claude Code の設定ファイルや資格情報は読みません。

### WSL2 から Windows 側の翻訳サーバーへ接続する

WSL2 から Windows 側の LM Studio 等への接続可否は、WSL のネットワーク構成（NAT / mirrored など）、翻訳サーバー側の待受アドレス設定、Windows ファイアウォール設定に依存します。

- WSL 内の `http://127.0.0.1:1234/v1` で接続できない構成では、Windows ホストの RFC1918 IP を `base_url` に明示します。

```toml
base_url = "http://192.168.1.50:1234/v1"
```

- 指定した IP が自分の Windows ホストであることを利用者が確認してください。任意の LAN サービスを信頼する設定ではありません。
- 接続前に Windows 側の翻訳サーバーがそのインターフェースで待ち受けていることと、Windows ファイアウォールが接続を許可していることを確認してください。

### 言語ポリシー（任意）

各 CLI の応答を英語にして `transpane` で翻訳表示したい場合、各 CLI の指示ファイルへ手動で設定する例です。`transpane` は設定ファイルを自動編集しません。

Codex の例:

```markdown
## Language Policy

- Accept user instructions in Japanese.
- Use English for plans, progress updates, conversational responses,
  final reports, and communication between agents.
- Do not provide a Japanese translation of conversational responses;
  an external presentation layer handles translation.
- Preserve the language required by project instructions and artifacts.
```

Claude Code（`~/.claude/CLAUDE.md` 等）の例:

```markdown
## Language policy

- Accept user instructions in their original language, including Japanese.
- Write conversational responses, progress updates, and final reports in English.
- A local presentation layer translates these responses for the user.
- Follow project-specific language requirements for code, comments, documents, and other artifacts.
- Do not alter commands, paths, identifiers, or structured protocol fields for translation.
```

### トラブルシューティング

| 症状 | 確認事項 |
|---|---|
| `doctor` でモデルが見つからない | `curl -s http://127.0.0.1:1234/v1/models` の ID を `model` に設定する |
| 接続失敗になる | 翻訳サーバーの起動状態、待受アドレス、Windows ファイアウォール、WSL ネットワーク構成を確認する。必要なら Windows ホストの RFC1918 IP を設定する |
| Codex のセッションが出ない | `CODEX_HOME`、`sessions/**/rollout-*.jsonl`、`session_meta` を確認する |
| Claude Code のセッションが出ない | `CLAUDE_CONFIG_DIR` / `~/.claude/projects` 配下の `<project>/<uuid>.jsonl` を確認し、`transpane --source claude doctor` で root を確認する |
| `対象イベント未検出` / `未対応の履歴形式` | CLI 更新による形式変化や、内部 wrapper・synthetic 応答のみのセッションの可能性がある。`transpane inspect --session <id>` で件数を確認する（本文は送信しない） |
| Claude Code で応答が出ない | `thinking` / `tool_use` / `tool_result` / `subagents/` / 内部 wrapper は対象外。通常の assistant `text` だけが表示される |
| `部分翻訳` のままになる | 保護マーカーの復元失敗、1000 文字超の分割不可、または一部セグメントの失敗。`r` で失敗分を再試行する |
| キャッシュの警告が出る | `${XDG_CACHE_HOME:-~/.cache}/transpane`（`0700`）と DB（`0600`）の権限を確認する。既存 DB は自動変更・削除されない |

## 安全性と制約

### ローカル HTTP の境界

- `base_url` は HTTP・IP リテラル・パス `/v1` のみ許可します。
- 許可 IP は loopback（`127.0.0.0/8`, `::1`）と RFC1918（`10/8`, `172.16/12`, `192.168/16`）だけです。ホスト名、userinfo、query、fragment、公開 IP、HTTP redirect は拒否し、プロキシ環境変数も無視します。
- 送信するのは `POST /v1/chat/completions`（`stream: false`）のみで、同時要求は 1、保留キューは最大 32 件です。

### 読み取り専用と資格情報の保護

- `CODEX_HOME/sessions/` と `CLAUDE_CONFIG_DIR/projects/` 配下は読み取り専用です。作成・書換え・削除・移動・chmod は行わず、symlink と許可 root 外パスは拒否します。
- 翻訳サーバーへ送るのは許可イベントの assistant 公開テキスト（および Codex の `Plan`）だけです。ユーザー入力、`thinking`、tool 入出力、system/developer プロンプト、subagent 内部通信、内部 wrapper は送信しません。
- PEM 秘密鍵、Bearer token、代表的な API キー形式、認証情報付き URL を含む行は送信しません。ただし **検出の完全性は保証できません**。実 transcript には資格情報が含まれ得るため、issue・fixture・PR へ添付しないでください。疎通確認で本文を送る場合も合成した無害な英文を使い、ローカルサーバー側の要求ログ保持は利用者が確認してください。
- 診断出力（`doctor` / `sessions` / `inspect`）に原文・訳文・HTTP body・トークンは出力しません。端末の ANSI/OSC 制御コードは表示時に除去します。
- 表示専用ツールです。承認や危険なコマンドの実行可否は、必ず各 CLI 側の原文で判断してください。

### 翻訳対象と Markdown 保護

- 翻訳するのは、トップレベル段落・単純リスト項目（入れ子なし）・1 段引用・ATX 見出しの **1 行の通常文** だけです。
- コードフェンス、インデントコード、HTML ブロック、表、画像、入れ子リスト、複数行ブロック、数式、構造化データ、独立したコマンド行（`$ ...`）は原文のまま保持します。
- インラインコード、Markdown リンク、URL、パス、ファイル名、CLI オプション、環境変数、識別子、関数呼び出し、バージョン表記は ASCII マーカーで保護し、復元時に欠落・重複・順序変更・未知マーカーが 1 つでもあればその段落は原文のまま表示します。
- 日本語・CJK を含む文や ASCII 英字を含まない文は送信しません（保守的な文字種フィルタであり、翻訳先言語の自動検出ではありません）。
- 長文は 1000 Unicode code point 以下へ分割します。安全に分割できない場合は原文を保持します。

### キャッシュ

- 場所: `${XDG_CACHE_HOME:-~/.cache}/transpane/translations.sqlite3`（ディレクトリ `0700`、DB `0600`）。権限が広い場合は自動変更せず診断して利用停止します。
- 保存するのは翻訳成功結果だけです。元の transcript や入力本文そのものは保存しません。
- キャッシュキーは v2 形式（`translation_policy_version = 2`、モデル・`target_lang`・有効 `form`・`base_url` 等を含む長さプレフィックス付き SHA-256）です。モデルを同じ ID のまま差し替えた場合は自動検知しないため、必要なら退避してください。
- 破損・ロック・書込不可時は既存 DB を削除せずメモリ処理へ切り替えます。

```bash
# 退避例（削除しない）
mv ~/.cache/transpane/translations.sqlite3 \
   ~/.cache/transpane/translations.sqlite3.bak-$(date +%Y%m%d)
```

### 非対応範囲

- Codex / Claude Code 本体の改造、PTY ラッパー、入力翻訳、翻訳結果の書き戻し、hooks の自動登録
- CLI の起動・承認・kill、Agent SDK / `claude -p` ラッパー / クラウド API 呼出
- `thinking`・tool I/O・subagent 通信・添付画像・Claude Code plan ファイル・プロジェクトファイルの自動翻訳
- rewind / fork 元履歴 / compaction 後の有効 context 再構成
- 翻訳サーバーの起動・管理、Web UI、複数セッションの同時監視（切替は可能）
- Windows ネイティブ動作、Linux arm64、macOS、WSL から Windows 側 Claude Code 履歴の暗黙探索

### 確認済み環境と未確認事項

- **実ログ形式の確認（Python 版で確認した構造）**: Codex CLI `0.169.0`（実ログ 16 ファイル、`paginated` を確認。`legacy` と `Plan` は合成 fixture で検証）、Claude Code CLI `2.1.285`（実ログ 146 ファイル、transcript `version` `2.1.205`〜`2.1.259` の構造を確認）。transcript は内部形式のため、上記以外の版・形の互換性は保証しません。
- **翻訳確認**: LM Studio 上の `plamo-3-translate-2b` で `en -> ja` を確認しています。非日本語 `target_lang` の実モデル翻訳品質、実 RTL 端末表示、実機の Claude Code 実画面・実切替は自動テストでは未確認です（多言語プロンプト生成・キャッシュ分離・折り返しは mock と回帰テストで検証）。
- **性能**: Python 版の参考値（合成ログ・同一マシン・ウォーム状態・5 回）は、原文表示 中央値 100ms（最大 281ms）、翻訳完了 中央値 507ms（最大 685ms）、モデル初回ロード時 約 11.6 秒です。**Go 版の実測性能は未測定です。** 翻訳の支配要因は外部モデル生成時間であり、Go 移行は速度改善を目的としていません。

## 開発と移行

### 最小限の開発コマンド

Go 版の開発・検証は `mise` で固定したツールチェーンを使います。

```bash
mise install
mise run check        # go vet + go test + 必須 golangci-lint
mise run build        # CGO_ENABLED=0 Linux amd64
```

### Python 版からの移行とロールバック

Go 版は既存の設定ファイル、transcript、SQLite キャッシュ DB をそのまま開けます（SQLite スキーマは維持）。多言語 `target_lang` 対応に伴いキャッシュキーを v2 へ分離したため、旧 v1 レコードとは一致せず初回は再翻訳されますが、旧 v1 レコード自体は削除せず残ります。**既存キャッシュ DB は削除しないでください。**

問題が発生した場合は、Python 版を含む固定コミットを別 worktree にチェックアウトし、`uv run transpane` で旧実装を明示的に起動できます（裸の `transpane` を実行すると `PATH` 上の Go 版が起動し得るため、`uv run` 経由で実行してください）。Go 版で `config.toml` に `target_lang` を追記している場合、旧 Python 版は未知項目としてエラーにするため、ロールバック時は `target_lang` 行を外してください。

```bash
git worktree add /tmp/transpane-python f199bb6cce011c80d28f7cdfe91929d62d30c08f
cd /tmp/transpane-python
uv sync --locked
uv run which transpane
uv run transpane doctor
```

使い終えたら `git worktree remove /tmp/transpane-python` で後片付けできます。

### 関連ドキュメント

- [開発者ガイド](docs/development.md): 環境構築、合成データによる検証、変更・PR 手順、mise タスク・CI、残存 Python 実装の位置付け
- [現行実装の技術概要](docs/architecture.md): パッケージ構成、依存方向、transcript 読取、Monitor 状態所有、翻訳フロー、安全境界、TUI の責務
- [保守性 Quality Gate](docs/quality-gate.md): 品質基準、必須・警告・診断、depguard、例外運用、マージ制御の正本
- [AGENTS.md](AGENTS.md): 開発エージェントの行動規範とレビュー境界
- [Go 移植設計書](docs/superpowers/specs/transpane-go-migration-design-v1.0.md): 承認済みの設計判断と互換性方針
- [Session Picker 設計書](docs/superpowers/specs/2026-11-28-session-picker-design.md): セッション選択画面の設計
- [Go 移植検証レポート](docs/superpowers/plans/2026-11-26-go-migration-report.md): 移行時の検証記録（G01〜G26）
