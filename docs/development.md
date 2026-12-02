# 開発者ガイド

この文書は、現行 Go 版 Transpane の開発環境構築、ビルド、検証、変更手順を扱う。
設計の全体像は [現行実装の技術概要](architecture.md)、保守性検査と例外運用は [保守性 Quality Gate](quality-gate.md)、開発エージェントの行動規範は [AGENTS.md](../AGENTS.md) を参照する。

## 文書の役割と正本管理

同一の数値や規範を複数文書へ複製せず、以下の役割分担と正本を守る。

| 文書・設定 | 役割 | 更新責任 |
|---|---|---|
| [README.md](../README.md) | 利用者向けの導入・設定・操作手順 | 利用者向け仕様の変更時 |
| `docs/development.md`（本書） | 開発環境構築、ビルド、検証、変更・PR 手順 | 開発手順・タスク・CI 導線の変更時 |
| [docs/architecture.md](architecture.md) | 現行 Go 実装のパッケージ構成、データフロー、契約 | 実装構造・責務・安全境界の変更時 |
| [docs/quality-gate.md](quality-gate.md) | 品質基準、必須・警告・診断、例外、マージ制御の正本 | 品質ゲート方針変更時（要明示レビュー） |
| [AGENTS.md](../AGENTS.md) | 開発エージェントの行動規範とレビュー境界 | エージェント規範変更時（要明示レビュー） |
| `mise.toml` / `.golangci.yml` / `.golangci-advisory.yml` / `.github/workflows/check.yml` | ツール固定版、lint 設定、CI 実行経路の実体 | 各設定の変更時（要明示レビュー） |
| [docs/superpowers/specs/](superpowers/specs/transpane-go-migration-design-v1.0.md) | 承認済みの設計判断（Go 移植設計書、Session Picker 設計書など） | 設計判断の記録。履歴を無断改稿しない |
| `docs/superpowers/plans/` | 過去の作業計画・導入経緯・実測レポート | 実行証跡として保持。無断削除しない |

実装と既存 spec に差異を見つけた場合は、コード・テスト・設定の事実を明示し、独断で仕様変更しない。

## 対応環境と前提ツール

開発とリリースビルドの確認済み環境は WSL2 上の Linux amd64 である。
Windows ネイティブ、Linux arm64、macOS は未確認・未保証とする。

必要な前提ツールを以下に示す。

- `git`
- `mise`（Go ツールチェーンのバージョン固定に使用）
- `gcc` または C コンパイラ（`mise run race` の `CGO_ENABLED=1` 実行に必要）
- `python3`（任意。本書のローカル mock サーバー検証に使用）
- `uv`（任意。Python oracle の再生成や旧 Python テストを実行する場合のみ必要）

Go、`golangci-lint`、`govulncheck` の固定バージョンは [mise.toml](../mise.toml) を正本とする。
`mise run quality:diagnose` は `mise x` で固定版の Rust と `omen-cli` をオンデマンド実行するため、通常の `mise install` には含まれない。

## セットアップからビルド・起動まで

1. リポジトリを取得し、固定版の Go ツールチェーンを導入する。

```bash
git clone https://github.com/yuggr/transpane.git
cd transpane
mise install
```

2. 導入されたバージョンを確認する。CI と同様に `GOTOOLCHAIN=local` で暗黙のツールチェーン切替を防げる。

```bash
GOTOOLCHAIN=local mise exec -- go version
mise exec -- golangci-lint --version
mise exec -- govulncheck -version
```

3. 必須の品質検査を実行し、初期状態が通ることを確認する。

```bash
mise run check
```

4. CGO 不要の Linux amd64 バイナリをビルドし、バージョン表示を確認する。

```bash
mise run build
./dist/transpane --version
```

開発中は `mise exec -- go run ./cmd/transpane --help` でも起動できる。

## 動作確認方法

動作確認は、合成データとローカル mock サーバーによる再現可能な検証と、実機環境での手動検証を区別して行う。
実ログには資格情報や機密文字列が含まれ得るため、issue・fixture・PR へ添付しない。

### 1. 合成 transcript とローカル mock サーバーによる検証

個人の `~/.config`、`~/.cache`、`~/.codex`、`~/.claude` へ一切触れずに、`doctor` / `sessions` / `inspect` とローカル HTTP 接続を確認できる。

1. 一時ディレクトリを作り、設定と合成 fixture（`testdata/compat/`）を配置する。

```bash
WORK=$(mktemp -d)
mkdir -p \
  "$WORK/config/transpane" \
  "$WORK/cache" \
  "$WORK/codex/sessions/2026/11/25" \
  "$WORK/claude/projects/demo"
chmod 0700 "$WORK/cache"

cp testdata/compat/codex_paginated.jsonl \
  "$WORK/codex/sessions/2026/11/25/rollout-2026-11-25-compat.jsonl"
cp testdata/compat/11111111-1111-4111-8111-111111111111.jsonl \
  "$WORK/claude/projects/demo/11111111-1111-4111-8111-111111111111.jsonl"

cat <<'EOF' > "$WORK/config/transpane/config.toml"
[translation]
base_url = "http://127.0.0.1:18080/v1"
model = "plamo-3-translate-2b"
target_lang = "ja"
form = "polite"
EOF
```

2. 別ターミナルで `127.0.0.1:18080` に OpenAI 互換の mock サーバーを起動する。

```bash
python3 - <<'PY'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/v1/models":
            self.send_error(404)
            return
        body = json.dumps({"data": [{"id": "plamo-3-translate-2b"}]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        if self.path != "/v1/chat/completions":
            self.send_error(404)
            return
        length = int(self.headers.get("Content-Length", "0"))
        req = json.loads(self.rfile.read(length).decode("utf-8"))
        user_text = req["messages"][-1]["content"]
        body = json.dumps({
            "choices": [{
                "finish_reason": "stop",
                "message": {"content": f"[mock-ja] {user_text}"},
            }]
        }).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, fmt, *args):
        pass

HTTPServer(("127.0.0.1", 18080), Handler).serve_forever()
PY
```

3. 環境変数を一時ディレクトリへ向け、`doctor`・`sessions`・`inspect` を実行する。

```bash
XDG_CONFIG_HOME="$WORK/config" \
XDG_CACHE_HOME="$WORK/cache" \
CODEX_HOME="$WORK/codex" \
CLAUDE_CONFIG_DIR="$WORK/claude" \
  ./dist/transpane doctor

XDG_CONFIG_HOME="$WORK/config" \
XDG_CACHE_HOME="$WORK/cache" \
CODEX_HOME="$WORK/codex" \
CLAUDE_CONFIG_DIR="$WORK/claude" \
  ./dist/transpane sessions

XDG_CONFIG_HOME="$WORK/config" \
XDG_CACHE_HOME="$WORK/cache" \
CODEX_HOME="$WORK/codex" \
CLAUDE_CONFIG_DIR="$WORK/claude" \
  ./dist/transpane inspect --session codex:compat-codex

XDG_CONFIG_HOME="$WORK/config" \
XDG_CACHE_HOME="$WORK/cache" \
CODEX_HOME="$WORK/codex" \
CLAUDE_CONFIG_DIR="$WORK/claude" \
  ./dist/transpane inspect --session claude:11111111-1111-4111-8111-111111111111
```

上の CLI コマンドで確認できる範囲は以下のとおりである。

- `doctor`: 設定読込、root の読取権限、キャッシュ権限、`GET /v1/models` 接続とモデル ID の一致（翻訳本文は送信しない）
- `sessions` / `inspect`: セッション発見、形式判定、イベント抽出件数の確認（HTTP 通信は行わない）

`POST /v1/chat/completions` の翻訳送信、検証・キャッシュ保存、画面反映・キー操作（`o` / `r` / `h` / `s` / `q`）まで通して確認するには、対話端末（TTY）上で同じ環境変数を指定して `./dist/transpane` を起動し、セッションを選択する（自動テストでは `internal/monitor` と `internal/tui` のテストで検証している）。
検証が終わったら mock サーバーを停止し、`rm -rf "$WORK"` で一時ディレクトリを削除する。

### 2. 実機検証（LM Studio と Codex / Claude Code CLI）

実モデルでの翻訳結果や端末描画を確認する場合は、ローカルまたは Windows ホスト上の LM Studio 等を起動し、実環境設定（`${XDG_CONFIG_HOME:-~/.config}/transpane/config.toml`）で `transpane doctor` と TUI を確認する。

- WSL2 から Windows 側の LM Studio へ接続する場合は、Windows ホストの RFC1918 IP を `base_url` に明示する（設定の詳細は [README.md](../README.md) を参照）。
- 翻訳サーバーの疎通確認に本文を送る場合も、実ログではなく無害な合成英文を使う。
- Claude Code 実画面・実切替や、日本語以外の `target_lang`（RTL 端末表示を含む）の実モデル翻訳品質は、このリポジトリの自動テストでは未検証であり、必要時に手動で確認する。

## 通常の変更手順と PR の流れ

1. 対象 Issue の要件、対象外、受入条件を確認する。
2. 変更対象の現行コード、テスト、データ契約、および [現行実装の技術概要](architecture.md) と設計書を確認する。
3. 最新の `origin/main` から作業ブランチを切る（例: `feat/issue-<番号>-<概要>`、`fix/...`、`docs/...`、`ci/...`）。
4. 最小限の変更を実装し、観測可能な振る舞いを検証するテストを追加・更新する。
   - 依存方向は `.golangci.yml` の `depguard` に従う。新しい `internal/` パッケージやサブパッケージを追加する場合は [保守性 Quality Gate](quality-gate.md) §3 の手順に従う。
5. ローカルで必須検査と必要な追加検査を実行する（次節を参照）。
6. レビュー境界ファイル（`.golangci.yml`、`.golangci-advisory.yml`、`scripts/quality/**`、`.github/workflows/**`、`mise.toml`、`AGENTS.md`、`docs/quality-gate.md`）を変更した場合は、通常の製品変更と分けて理由と例外条件を明記する。
7. 独立した PR を作成し、関連 Issue を `Closes #<番号>` で紐付ける。PR 本文には設計判断、品質検査の結果、警告の有無、例外、未検証事項を記載する。merge・タグ作成・公開・リポジトリ管理設定の変更は承認なしに行わない。

## 品質検査・タスク・CI

主要なタスクは [mise.toml](../mise.toml)、CI は [.github/workflows/check.yml](../.github/workflows/check.yml) で定義している。
品質基準の閾値、baseline 運用、警告と診断の扱い、GitHub の required status checks とマージ制御の違いは [保守性 Quality Gate](quality-gate.md) を正本とする。

### mise タスクと追加コマンド

| コマンド | 目的 | 実行タイミング |
|---|---|---|
| `mise run check` | `go vet`、`go test ./...`、必須 `golangci-lint`（`gocognit`・`depguard`・`gosec` 等）を実行 | すべての変更で必須 |
| `mise run race` | `CGO_ENABLED=1 go test -race ./...` でデータ競合を検査 | 並行処理・Monitor・TUI・CLI の変更時、PR 前 |
| `mise run fuzz` | 保護・transcript・URL 検証の 5 fuzz target を各 30 秒実行 | parser・protection・URL 検証の変更時 |
| `mise run vuln` | `govulncheck ./...` で既知脆弱性を検査 | 依存更新時、PR 前 |
| `mise run build` | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64` で静的バイナリ `dist/transpane` を生成 | PR 前、ビルド・CLI 変更時 |
| `mise run quality:build` | 品質ゲート CLI（`./scripts/quality`）を `dist/quality` へビルド | `quality:*` タスクが自動で事前実行 |
| `mise run quality:advisory` | `./dist/quality` で非ブロッキング警告（`gocyclo`、`funlen`、本番 Go ファイル行数）を報告 | 本番 Go コード変更時 |
| `mise run quality:selftest` | `./dist/quality selftest` と `go test ./scripts/quality` で品質ゲートの検出能力を自己検証 | 品質設定・検査コード変更時、PR 前 |
| `mise run quality:diagnose` | `BASE_REF`（既定 `origin/main`）と `HEAD` を `./dist/quality diagnose` 経由の Omen で比較診断（初回は Rust/Omen ビルドに数分かかる） | 複雑な変更の診断時（コミット済み HEAD を対象） |
| `mise exec -- golangci-lint fmt --diff` | `gofumpt`・`goimports` の差分を確認 | PR 前（CI `test` ジョブで実行） |
| `mise exec -- go mod verify` | `go.mod` / `go.sum` の整合性を確認 | 依存変更時、PR 前（CI `test` ジョブで実行） |
| `git diff --check` | 末尾空白やコンフリクトマーカーを検査 | PR 前（CI `test` ジョブで実行） |
| `mise exec -- go test ./internal/compat` | `testdata/compat/` の合成 fixture と Python oracle golden の整合性を確認 | transcript・protection・cache 変更時 |

### CI ジョブの構成

`.github/workflows/check.yml` は `push` と `pull_request` で以下の 5 ジョブを実行する（権限はすべて `contents: read`）。

- `test`: `git diff --check`、`go mod verify`、`go test ./...`、`go vet ./...`、`golangci-lint run ./...`、`golangci-lint fmt --diff`、`govulncheck ./...`
- `quality`: `mise run quality:advisory`（警告のみ・終了 0）と `mise run quality:selftest`
- `diagnostics`: `mise run quality:diagnose` の結果を Job Summary へ出力（診断値の増加では失敗しない。計測基盤の異常のみ失敗）
- `race`: `CGO_ENABLED=1 go test -race ./...`
- `build`: `CGO_ENABLED=0` 静的バイナリをビルドし、`file` / `ldd` / `--version` を確認したうえで `transpane-linux-amd64.tar.gz` と `SHA256SUMS` を artifact 化

必須チェック（`test` / `quality` / `race` / `build`）と非必須チェック（`diagnostics`）、およびリポジトリの Rulesets / branch protection 設定との関係は [保守性 Quality Gate](quality-gate.md) §8 を参照する。

## Go 実装・残存 Python 実装・テストの使い分け

### Go 実装と残存 Python 実装の位置付け

- **現行実装（正本）**: `cmd/transpane/` と `internal/` 配下の Go コード、および `scripts/quality/` の Go 製品質ゲート CLI。リリースバイナリおよび通常の CI（`test` / `quality` / `diagnostics` / `race` / `build`）は Python や `uv` を必要としない。
- **残存 Python 実装**: `src/transpane/`、`tests/`、`pyproject.toml`、`uv.lock`。Go 移行時の基点オラクルとロールバック参照として残している。新機能追加先ではない。
- **Python oracle**: `scripts/compat/oracle.py`。`testdata/compat/` の合成 fixture（`codex_paginated.jsonl`、`11111111-1111-4111-8111-111111111111.jsonl`、`markdown.md`）を Python 実装で処理し、`testdata/compat/golden.json` を出力する開発専用スクリプト。再生成する場合は `uv run python scripts/compat/oracle.py > testdata/compat/golden.json` を実行する（`uv` 環境が必要。キャッシュキーは Issue #12 で Go 版が v2 へ移行したため、`internal/compat/compat_test.go` は Codex/Claude 抽出と Markdown 保護の一致、および v2 キーが旧 v1 ハッシュと衝突しないことを検証する）。

### テストの使い分け

| 対象 | パス・コマンド | 目的 |
|---|---|---|
| パッケージ単体・契約テスト | `go test ./...` | config、domain、transcript、protection、cache、translate、monitor、tui、cli の振る舞い検証 |
| 同期・キャンセル境界テスト | `go test ./internal/monitor`（`barrier_test.go`, `monitor_test.go`, `scheduler_test.go`） | 世代切替、revision 更新、pause/reconnect、履歴読戻し、終了順序の決定論的検証 |
| 互換性回帰テスト | `go test ./internal/compat` | `testdata/compat/golden.json` と現行 Go 実装の比較 |
| 依存スモークテスト | `go test ./internal/deps` | goldmark、go-toml、modernc.org/sqlite、bubbletea/viewport の基本動作確認 |
| 競合検出 | `mise run race` | Monitor・Catalog・TUI 間のデータ競合検出 |
| Fuzz テスト | `mise run fuzz` | `FuzzProtect`、`FuzzValidate`、`FuzzDecodeObject`、`FuzzLineSplitter`、`FuzzValidateBaseURL` の境界入力検証 |
| 品質ゲート自己検証 | `mise run quality:selftest` | `./dist/quality selftest` と `go test ./scripts/quality` による検査定義の検証 |
| 旧 Python テスト（任意） | `uv run pytest` | 残存 Python 実装の参照確認（通常 Go 開発では不要） |

## トラブルシューティング・権限・未確認環境

### 開発時によくある問題

| 症状 | 原因と対処 |
|---|---|
| `go: command not found` または想定外の Go 版が使われる | `mise install` 後、`mise exec -- ...` または `mise activate` 済みのシェルで実行する。CI と揃える場合は `GOTOOLCHAIN=local` を付ける |
| `mise run race` が失敗する | `-race` は `CGO_ENABLED=1` と C コンパイラ（`gcc`）を必要とする。C コンパイラの導入を確認する |
| `mise run quality:diagnose` が初回非常に遅い、または未コミット変更が反映されない | 初回のみ `mise.toml` で固定した Rust と `omen-cli` を `mise x` でソースビルドする（導入時の実測で約 4 分）。また `./dist/quality diagnose`（`scripts/quality/diagnose.go`）はコミット済み `HEAD` を `git archive` して比較するため、計測したい変更をコミットしてから実行する |
| 合成検証で `キャッシュディレクトリの権限が広すぎます` が出る | `XDG_CACHE_HOME` 配下の `transpane` ディレクトリが `0700`、DB ファイルが `0600` である必要がある。`chmod 0700` を確認する（既存 DB の権限は自動変更されない） |
| WSL2 から Windows 側 LM Studio に接続できない | WSL のネットワーク構成（NAT / mirrored 等）やサーバー側の待受設定・Windows ファイアウォールに依存する。`127.0.0.1` で届かない構成では、Windows ホストの RFC1918 IP を `base_url` に設定し、待受アドレスとファイアウォールを確認する |

### 必要な権限

- **ローカル開発**: `CODEX_HOME` と `CLAUDE_CONFIG_DIR` は読み取り専用でアクセスする。書き込みは `${XDG_CACHE_HOME:-~/.cache}/transpane/`（0700/0600）と作業リポジトリ内のみ。
- **CI**: `.github/workflows/check.yml` は `contents: read` のみで動作し、secrets や書込権限を要求しない。
- **GitHub 操作**: PR 作成・push にはリポジトリへの書込権限が必要。merge、タグ作成、リリース公開、Rulesets / branch protection の変更は別承認で扱う。

### 未確認環境

- Windows ネイティブ環境、Linux arm64、macOS でのビルド・実行・テスト
- 実機の Claude Code CLI・LM Studio を接続した自動 E2E テスト
- 日本語以外の `target_lang` の実モデル翻訳品質および RTL 端末での実表示

## AI エージェントを使う場合

開発エージェントを使用して変更する場合も、人間と同じ正本・品質検査・レビュー境界に従う。
エージェント向けの行動規範、禁止事項、レビュー境界は [AGENTS.md](../AGENTS.md) を正本とし、品質検査の運用は [保守性 Quality Gate](quality-gate.md) を参照する。
