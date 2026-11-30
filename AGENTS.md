# AGENTS.md

Transpane の開発エージェント向け規範。仕様の正本は
`docs/superpowers/specs/transpane-go-migration-design-v1.0.md`、保守性検査の運用は
`docs/quality-gate.md` とする。重複した仕様書を作らない。

## 実装前

- 既存の実装、責務、データ契約、テストを確認する。Issue の要望だけで既存構造を置き換えない。
- 変更範囲を最小にし、KISS / YAGNI と既存機能の再利用を優先する。
- `cmd → cli → tui/monitor → transcript/protection/cache/translate → domain/config`
  の依存方向を守る（`.golangci.yml` の depguard）。
- Monitor の単一イベントループと状態所有、transcript の読み取り専用契約、翻訳・
  キャッシュ・安全境界を維持する。
- 巨大ファイルへの責務集中、不要な抽象化・fallback・依存追加・状態所有者の追加を避ける。

## 禁止

- 数値を下げるためだけの関数分割、テストの水増し、期待値の無断変更。
- `nolint` の追加、品質ゲート・baseline・閾値の無断変更。
- 無関係な製品機能の変更や、Issue の対象外作業の同乗。

## 品質検査

```sh
mise run check              # 必須: vet / test / golangci-lint
mise run quality:advisory   # 警告のみ: gocyclo / funlen / ファイル行数
mise run quality:selftest   # 合成コードで検出能力を確認
mise run quality:diagnose   # Omen の base/head 診断
mise run race
mise run fuzz
mise run vuln
mise run build
golangci-lint fmt --diff
```

必須検査の失敗は修正する。警告は Job Summary で確認し、新規の実質的な悪化だけを
レビューで判断する。Omen の集計値の増加だけを理由に失敗させない。

## レビュー境界

`.golangci.yml`、`.golangci-advisory.yml`、`scripts/quality/**`、
`.github/workflows/**`、`.github/CODEOWNERS`、`mise.toml`、`AGENTS.md`、`docs/quality-gate.md`
の変更は明示的なレビュー対象とする。例外は対象・根拠・承認・見直し条件を PR に記録する。

## PR 報告

設計上の判断、品質検査の結果、警告、例外、未検証事項を報告する。機械検査で
判定できない責務や設計の妥当性はレビューで確認する。
