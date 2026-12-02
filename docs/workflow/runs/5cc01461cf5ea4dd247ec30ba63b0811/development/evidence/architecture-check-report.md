# 代码与架构规范检查

- 规则扫描：未发现规则违规（仅限已声明的规则）。
- 模型评审：未执行模型评审。

规则检查依据已声明的依赖约束；模型意见需复核。本报告不判定产品业务功能通过或失败。

## 规则违规

声明范围内未发现规则违规。

## 模型架构发现（待复核）

未执行模型评审。

## 逐项评审与限制


## 执行记录与检查范围

工具版本：0.4.1
Git HEAD：56cb2f23f69f4255138275aeffb18dcf01c347a8
源码摘要：2c9b077618e273757c15332d203d2a2c8e0473d297c42e967f0e83e18c7eb2c2

```json
{
  "scanned": [
    "cmd/model-relay/main.go",
    "internal/relay/accounting.go",
    "internal/relay/admin_response.go",
    "internal/relay/backup.go",
    "internal/relay/billing.go",
    "internal/relay/configuration.go",
    "internal/relay/console.go",
    "internal/relay/console_api.go",
    "internal/relay/console_clock.go",
    "internal/relay/console_keys.go",
    "internal/relay/console_overview.go",
    "internal/relay/console_reports.go",
    "internal/relay/console_storage.go",
    "internal/relay/console_summaries.go",
    "internal/relay/identity.go",
    "internal/relay/legacy_accounting.go",
    "internal/relay/location.go",
    "internal/relay/protocol.go",
    "internal/relay/proxy.go",
    "internal/relay/routed_proxy.go",
    "internal/relay/routing.go",
    "internal/relay/routing_latency.go",
    "internal/relay/routing_latency_storage.go",
    "internal/relay/security.go",
    "internal/relay/server.go",
    "internal/relay/store.go",
    "internal/relay/upgrade.go",
    "internal/relay/video_api.go",
    "internal/relay/video_policy.go",
    "internal/relay/video_provider.go",
    "internal/relay/video_schema.go",
    "internal/relay/video_store.go",
    "internal/relay/video_worker.go",
    "internal/relay/web.go",
    "web/scripts/asset-manifest.mjs",
    "web/scripts/console-build.mjs",
    "web/scripts/source-digest.mjs",
    "web/scripts/theme-init-build.mjs",
    "web/src/app/App.tsx",
    "web/src/app/dialogs.tsx",
    "web/src/app/env.d.ts",
    "web/src/app/theme-preflight.ts",
    "web/src/app/theme.tsx",
    "web/src/features/billing.tsx",
    "web/src/features/editors.tsx",
    "web/src/features/keys.tsx",
    "web/src/features/limits.tsx",
    "web/src/features/models.tsx",
    "web/src/features/overview.tsx",
    "web/src/features/playground.tsx",
    "web/src/features/records.tsx",
    "web/src/features/services.tsx",
    "web/src/features/tenants.tsx",
    "web/src/features/usage.tsx",
    "web/src/features/videos.tsx",
    "web/src/main.tsx",
    "web/src/shared/api.ts",
    "web/src/shared/context.ts",
    "web/src/shared/copy.ts",
    "web/src/shared/error-codes.ts",
    "web/src/shared/errors.ts",
    "web/src/shared/format.ts",
    "web/src/shared/modal-scroll.ts",
    "web/src/shared/paths.ts",
    "web/src/shared/router.ts",
    "web/src/shared/theme.ts",
    "web/src/shared/ui.tsx",
    "web/src/shared/usePageAction.ts",
    "web/src/shared/usePageData.ts",
    "web/vite.config.ts"
  ],
  "excluded": [
    "cmd/model-relay/deployment_test.go",
    "cmd/model-relay/main_test.go",
    "internal/relay/boundary_test.go",
    "internal/relay/configuration_test.go",
    "internal/relay/connection_lifecycle_test.go",
    "internal/relay/console_assets_test.go",
    "internal/relay/console_clock_queue_test.go",
    "internal/relay/console_clock_recovery_test.go",
    "internal/relay/console_contract_test.go",
    "internal/relay/console_favorites_test.go",
    "internal/relay/console_http_test.go",
    "internal/relay/console_migration_test.go",
    "internal/relay/console_process_test.go",
    "internal/relay/console_resource_matrix_test.go",
    "internal/relay/console_review_regression_test.go",
    "internal/relay/console_summaries_test.go",
    "internal/relay/console_test.go",
    "internal/relay/console_v3_test.go",
    "internal/relay/crash_test.go",
    "internal/relay/embeddings_test.go",
    "internal/relay/health_test.go",
    "internal/relay/inprocess_test.go",
    "internal/relay/lifecycle_test.go",
    "internal/relay/location_test.go",
    "internal/relay/metering_regression_test.go",
    "internal/relay/persistence_test.go",
    "internal/relay/protocol_role_test.go",
    "internal/relay/qa_connection_contract_test.go",
    "internal/relay/relay_test.go",
    "internal/relay/routing_boundary_test.go",
    "internal/relay/routing_contract_regression_test.go",
    "internal/relay/routing_http_test.go",
    "internal/relay/routing_latency_recovery_test.go",
    "internal/relay/routing_latency_test.go",
    "internal/relay/routing_test.go",
    "internal/relay/single_fixture_test.go",
    "internal/relay/sse_terminal_regression_test.go",
    "internal/relay/upgrade_test.go",
    "internal/relay/version_test.go",
    "internal/relay/video_test.go",
    "web/tests/api.test.ts",
    "web/tests/app-harness.tsx",
    "web/tests/artifact.test.ts",
    "web/tests/async-body.test.tsx",
    "web/tests/billing-routes.test.tsx",
    "web/tests/dialogs.test.tsx",
    "web/tests/errors.test.ts",
    "web/tests/format.test.ts",
    "web/tests/limits-role.test.tsx",
    "web/tests/login.test.tsx",
    "web/tests/modal-scroll.test.ts",
    "web/tests/models-favorites.test.tsx",
    "web/tests/paths.test.ts",
    "web/tests/playground.test.tsx",
    "web/tests/records-navigation.test.tsx",
    "web/tests/router.test.ts",
    "web/tests/setup.ts",
    "web/tests/table.test.tsx",
    "web/tests/theme.test.tsx",
    "web/tests/videos.test.tsx"
  ],
  "assets": [
    "web/index.html",
    "web/src/styles/app.css",
    "web/src/styles/theme.css",
    "web/tsconfig.json"
  ],
  "context": [
    "AGENTS.md",
    "architecture.json",
    "docs/engineering/architecture-checks.md",
    "docs/engineering/console-architecture.md",
    "docs/engineering/sqlite-lifecycle.md",
    "docs/roadmap.md",
    "go.mod",
    "go.sum",
    "package-lock.json",
    "package.json"
  ]
}
```
