package db

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"testing"

	"one-host-pilot/backend/migrations"
)

func TestListMigrationsContainsInit(t *testing.T) {
	files, err := ListMigrations(migrations.FS)
	if err != nil {
		t.Fatalf("ListMigrations: %v", err)
	}
	if len(files) == 0 || files[0] != "001_init.sql" {
		t.Fatalf("expected 001_init.sql first, got %v", files)
	}
	found012 := false
	found013 := false
	found014 := false
	found015 := false
	found016 := false
	found017 := false
	found018 := false
	found020 := false
	found022 := false
	found023 := false
	found024 := false
	found025 := false
	found026 := false
	found027 := false
	found028 := false
	for _, f := range files {
		if f == "012_claude_full_access.sql" {
			found012 = true
		}
		if f == "013_claude_legacy_migrated.sql" {
			found013 = true
		}
		if f == "014_claude_four_tiers.sql" {
			found014 = true
		}
		if f == "015_claude_cli_runtime.sql" {
			found015 = true
		}
		if f == "016_claude_api_format.sql" {
			found016 = true
		}
		if f == "017_endpoint_dns_status.sql" {
			found017 = true
		}
		if f == "018_plugin_settings.sql" {
			found018 = true
		}
		if f == "020_clean_plugin_copy.sql" {
			found020 = true
		}
		if f == "022_dns_tencentcloud_dnspod.sql" {
			found022 = true
		}
		if f == "023_audit_operation_phases.sql" {
			found023 = true
		}
		if f == "024_claude_permission_matrix.sql" {
			found024 = true
		}
		if f == "025_metric_snapshots_retention_index.sql" {
			found025 = true
		}
		if f == "026_certificates_acme_accounts.sql" {
			found026 = true
		}
		if f == "027_managed_certificates.sql" {
			found027 = true
		}
		if f == "028_certificate_deploy_targets.sql" {
			found028 = true
		}
	}
	if !found012 {
		t.Fatalf("expected 012_claude_full_access.sql in migrations, got %v", files)
	}
	if !found013 {
		t.Fatalf("expected 013_claude_legacy_migrated.sql in migrations, got %v", files)
	}
	if !found014 {
		t.Fatalf("expected 014_claude_four_tiers.sql in migrations, got %v", files)
	}
	if !found015 {
		t.Fatalf("expected 015_claude_cli_runtime.sql in migrations, got %v", files)
	}
	if !found016 {
		t.Fatalf("expected 016_claude_api_format.sql in migrations, got %v", files)
	}
	if !found017 {
		t.Fatalf("expected 017_endpoint_dns_status.sql in migrations, got %v", files)
	}
	if !found018 {
		t.Fatalf("expected 018_plugin_settings.sql in migrations, got %v", files)
	}
	if !found020 {
		t.Fatalf("expected 020_clean_plugin_copy.sql in migrations, got %v", files)
	}
	if !found022 {
		t.Fatalf("expected 022_dns_tencentcloud_dnspod.sql in migrations, got %v", files)
	}
	if !found023 {
		t.Fatalf("expected 023_audit_operation_phases.sql in migrations, got %v", files)
	}
	if !found024 {
		t.Fatalf("expected 024_claude_permission_matrix.sql in migrations, got %v", files)
	}
	if !found025 {
		t.Fatalf("expected 025_metric_snapshots_retention_index.sql in migrations, got %v", files)
	}
	if !found026 {
		t.Fatalf("expected 026_certificates_acme_accounts.sql in migrations, got %v", files)
	}
	if !found027 {
		t.Fatalf("expected 027_managed_certificates.sql in migrations, got %v", files)
	}
	if !found028 {
		t.Fatalf("expected 028_certificate_deploy_targets.sql in migrations, got %v", files)
	}

	raw, err := fs.ReadFile(migrations.FS, "001_init.sql")
	if err != nil {
		t.Fatalf("read 001_init.sql: %v", err)
	}
	sql := string(raw)

	requiredTables := []string{
		"hosts",
		"host_credentials",
		"host_metric_snapshots",
		"host_inventory_snapshots",
		"host_anomalies",
		"projects",
		"business_services",
		"deployment_instances",
		"registered_domains",
		"hostname_endpoints",
		"endpoint_observations",
		"plugin_configs",
		"audit_logs",
		"claude_sessions",
		"claude_messages",
	}
	for _, tbl := range requiredTables {
		if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS "+tbl) {
			t.Errorf("001_init.sql missing CREATE TABLE IF NOT EXISTS %s", tbl)
		}
	}
}

func TestConnectEmptyURL(t *testing.T) {
	if _, err := Connect(context.Background(), "   "); err == nil {
		t.Fatal("expected error for empty database URL")
	}
}

func TestMigrateLiveDatabase(t *testing.T) {
	dbURL := os.Getenv("OHP_DATABASE_URL")
	if dbURL == "" {
		t.Skip("OHP_DATABASE_URL not set; skipping live PostgreSQL migration test")
	}

	ctx := context.Background()
	pool, err := Connect(ctx, dbURL)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer pool.Close()

	// Run twice to verify idempotency.
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate (1st run): %v", err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate (2nd run): %v", err)
	}

	var totalPlugins int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM plugin_configs`).Scan(&totalPlugins)
	if err != nil {
		t.Fatalf("query plugin_configs: %v", err)
	}
	if totalPlugins != 11 {
		t.Fatalf("expected 11 built-in plugins, got total=%d", totalPlugins)
	}

	var webSSHDefault bool
	var webSSHCategory string
	err = pool.QueryRow(ctx, `SELECT default_enabled, category FROM plugin_configs WHERE id = 'web-ssh'`).Scan(&webSSHDefault, &webSSHCategory)
	if err != nil {
		t.Fatalf("query web-ssh: %v", err)
	}
	if !webSSHDefault || webSSHCategory != "security" {
		t.Fatalf("expected web-ssh default_enabled=true category=security, got default=%v category=%q", webSSHDefault, webSSHCategory)
	}

	var looseleafDefault bool
	err = pool.QueryRow(ctx, `SELECT default_enabled FROM plugin_configs WHERE id = 'looseleaf-theme'`).Scan(&looseleafDefault)
	if err != nil {
		t.Fatalf("query looseleaf-theme: %v", err)
	}
	if looseleafDefault {
		t.Fatal("expected looseleaf-theme default_enabled=false")
	}

	var btDefault bool
	var btCategory string
	err = pool.QueryRow(ctx, `SELECT default_enabled, category FROM plugin_configs WHERE id = 'bt-panel'`).Scan(&btDefault, &btCategory)
	if err != nil {
		t.Fatalf("query bt-panel: %v", err)
	}
	if btDefault || btCategory != "integration" {
		t.Fatalf("expected bt-panel default_enabled=false category=integration, got default=%v category=%q", btDefault, btCategory)
	}

	var btTableExists bool
	err = pool.QueryRow(ctx, `SELECT to_regclass('public.host_bt_bindings') IS NOT NULL`).Scan(&btTableExists)
	if err != nil {
		t.Fatalf("check host_bt_bindings table: %v", err)
	}
	if !btTableExists {
		t.Fatal("expected host_bt_bindings table to exist")
	}

	var managedByExists, sourceExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='deployment_instances' AND column_name='managed_by'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='projects' AND column_name='source')
	`).Scan(&managedByExists, &sourceExists)
	if err != nil {
		t.Fatalf("check Phase 8 columns: %v", err)
	}
	if !managedByExists || !sourceExists {
		t.Fatalf("expected managed_by and source columns, got managed_by=%v source=%v", managedByExists, sourceExists)
	}

	var pluginSettingsExists, hostSSHExists, credLabelExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			to_regclass('public.plugin_settings') IS NOT NULL,
			to_regclass('public.host_ssh_configs') IS NOT NULL,
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='host_credentials' AND column_name='label')
	`).Scan(&pluginSettingsExists, &hostSSHExists, &credLabelExists)
	if err != nil {
		t.Fatalf("check Phase 9 schema: %v", err)
	}
	if !pluginSettingsExists || !hostSSHExists || !credLabelExists {
		t.Fatalf("expected Phase 9 tables/columns, got plugin_settings=%v host_ssh_configs=%v label=%v",
			pluginSettingsExists, hostSSHExists, credLabelExists)
	}

	var claudeConfigExists, claudePoliciesExists, claudeApprovalsExists, claudeDefaultRowExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			to_regclass('public.claude_config') IS NOT NULL,
			to_regclass('public.claude_host_policies') IS NOT NULL,
			to_regclass('public.claude_approvals') IS NOT NULL,
			EXISTS (SELECT 1 FROM claude_config WHERE id = 'default')
	`).Scan(&claudeConfigExists, &claudePoliciesExists, &claudeApprovalsExists, &claudeDefaultRowExists)
	if err != nil {
		t.Fatalf("check Claude core schema: %v", err)
	}
	if !claudeConfigExists || !claudePoliciesExists || !claudeApprovalsExists || !claudeDefaultRowExists {
		t.Fatalf("expected Claude core tables/seed, got config=%v policies=%v approvals=%v defaultRow=%v",
			claudeConfigExists, claudePoliciesExists, claudeApprovalsExists, claudeDefaultRowExists)
	}

	// Verify 014_claude_four_tiers.sql is applied, permits 'full_access', and rejects
	// both 'auto_fix' and invalid tiers, rolling back inside a transaction so zero synthetic rows leak.
	var migration014Applied bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '014_claude_four_tiers.sql')
	`).Scan(&migration014Applied); err != nil {
		t.Fatalf("check 014_claude_four_tiers migration: %v", err)
	}
	if !migration014Applied {
		t.Fatal("expected 014_claude_four_tiers.sql to be recorded in schema_migrations")
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for four_tiers check: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const testHostID = "test-db-full-access-check"
	if _, err := tx.Exec(ctx, `
		INSERT INTO hosts (id, name, hostname, probe_status)
		VALUES ($1, 'Test Full Access Host', $1, 'online')
	`, testHostID); err != nil {
		t.Fatalf("insert synthetic host: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO claude_host_policies (host_id, permission_tier)
		VALUES ($1, 'full_access')
	`, testHostID); err != nil {
		t.Fatalf("expected claude_host_policies to accept 'full_access', got: %v", err)
	}

	var storedTier string
	if err := tx.QueryRow(ctx, `
		SELECT permission_tier FROM claude_host_policies WHERE host_id = $1
	`, testHostID).Scan(&storedTier); err != nil {
		t.Fatalf("query stored permission_tier: %v", err)
	}
	if storedTier != "full_access" {
		t.Fatalf("expected stored permission_tier='full_access', got %q", storedTier)
	}

	for _, rejectedTier := range []string{"auto_fix", "invalid_tier"} {
		if _, err := tx.Exec(ctx, `SAVEPOINT rejected_tier_check`); err != nil {
			t.Fatalf("savepoint (%s): %v", rejectedTier, err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE claude_host_policies SET permission_tier = $1 WHERE host_id = $2
		`, rejectedTier, testHostID); err == nil {
			t.Fatalf("expected claude_host_policies CHECK constraint to reject %q", rejectedTier)
		}
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT rejected_tier_check`); err != nil {
			t.Fatalf("rollback to savepoint (%s): %v", rejectedTier, err)
		}
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx: %v", err)
	}

	// Verify 013_claude_legacy_migrated.sql is applied and claude_config.legacy_migrated exists.
	var migration013Applied, legacyMigratedColExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '013_claude_legacy_migrated.sql'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='claude_config' AND column_name='legacy_migrated' AND data_type='boolean')
	`).Scan(&migration013Applied, &legacyMigratedColExists)
	if err != nil {
		t.Fatalf("check 013_claude_legacy_migrated schema: %v", err)
	}
	if !migration013Applied || !legacyMigratedColExists {
		t.Fatalf("expected 013_claude_legacy_migrated.sql applied and claude_config.legacy_migrated boolean column, got applied=%v colExists=%v",
			migration013Applied, legacyMigratedColExists)
	}

	// Verify 015_claude_cli_runtime.sql is applied and its 3 columns exist with CHECK constraint.
	var migration015Applied, runtimeModeCol, cliSessionIDCol, lastContextTokensCol bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '015_claude_cli_runtime.sql'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='claude_config' AND column_name='runtime_mode' AND data_type='text'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='claude_sessions' AND column_name='cli_session_id' AND data_type='text'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='claude_sessions' AND column_name='last_context_tokens' AND data_type='bigint')
	`).Scan(&migration015Applied, &runtimeModeCol, &cliSessionIDCol, &lastContextTokensCol)
	if err != nil {
		t.Fatalf("check 015_claude_cli_runtime schema: %v", err)
	}
	if !migration015Applied || !runtimeModeCol || !cliSessionIDCol || !lastContextTokensCol {
		t.Fatalf("expected 015_claude_cli_runtime.sql and 3 columns, got applied=%v runtime_mode=%v cli_session_id=%v last_context_tokens=%v",
			migration015Applied, runtimeModeCol, cliSessionIDCol, lastContextTokensCol)
	}

	tx015, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for 015 runtime_mode check: %v", err)
	}
	defer func() { _ = tx015.Rollback(ctx) }()
	if _, err := tx015.Exec(ctx, `UPDATE claude_config SET runtime_mode = 'direct-api' WHERE id = 'default'`); err != nil {
		t.Fatalf("expected runtime_mode='direct-api' to succeed, got: %v", err)
	}
	if _, err := tx015.Exec(ctx, `UPDATE claude_config SET runtime_mode = 'claude-code' WHERE id = 'default'`); err != nil {
		t.Fatalf("expected runtime_mode='claude-code' to succeed, got: %v", err)
	}
	if _, err := tx015.Exec(ctx, `SAVEPOINT invalid_runtime_mode`); err != nil {
		t.Fatalf("savepoint invalid_runtime_mode: %v", err)
	}
	if _, err := tx015.Exec(ctx, `UPDATE claude_config SET runtime_mode = 'invalid-mode' WHERE id = 'default'`); err == nil {
		t.Fatal("expected claude_config runtime_mode CHECK constraint to reject 'invalid-mode'")
	}
	if _, err := tx015.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_runtime_mode`); err != nil {
		t.Fatalf("rollback savepoint invalid_runtime_mode: %v", err)
	}
	if err := tx015.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx015: %v", err)
	}

	// Verify 016_claude_api_format.sql is applied and claude_config.api_format enforces CHECK constraint.
	var migration016Applied, apiFormatCol bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '016_claude_api_format.sql'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='claude_config' AND column_name='api_format' AND data_type='text')
	`).Scan(&migration016Applied, &apiFormatCol)
	if err != nil {
		t.Fatalf("check 016_claude_api_format schema: %v", err)
	}
	if !migration016Applied || !apiFormatCol {
		t.Fatalf("expected 016_claude_api_format.sql and claude_config.api_format text column, got applied=%v api_format=%v",
			migration016Applied, apiFormatCol)
	}

	tx016, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for 016 api_format check: %v", err)
	}
	defer func() { _ = tx016.Rollback(ctx) }()
	if _, err := tx016.Exec(ctx, `UPDATE claude_config SET api_format = 'openai' WHERE id = 'default'`); err != nil {
		t.Fatalf("expected api_format='openai' to succeed, got: %v", err)
	}
	if _, err := tx016.Exec(ctx, `UPDATE claude_config SET api_format = 'anthropic' WHERE id = 'default'`); err != nil {
		t.Fatalf("expected api_format='anthropic' to succeed, got: %v", err)
	}
	if _, err := tx016.Exec(ctx, `SAVEPOINT invalid_api_format`); err != nil {
		t.Fatalf("savepoint invalid_api_format: %v", err)
	}
	if _, err := tx016.Exec(ctx, `UPDATE claude_config SET api_format = 'gemini' WHERE id = 'default'`); err == nil {
		t.Fatal("expected claude_config api_format CHECK constraint to reject 'gemini'")
	}
	if _, err := tx016.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_api_format`); err != nil {
		t.Fatalf("rollback savepoint invalid_api_format: %v", err)
	}
	if err := tx016.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx016: %v", err)
	}

	// Verify 018_plugin_settings.sql is applied and plugin_settings has scope_host_id,
	// encrypted_config, and composite primary key (plugin_id, scope_host_id).
	var migration018Applied, scopeHostIDCol, encryptedConfigCol bool
	var pkColCount int
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '018_plugin_settings.sql'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='plugin_settings' AND column_name='scope_host_id' AND data_type='text'),
			EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='plugin_settings' AND column_name='encrypted_config' AND data_type='text'),
			COALESCE((
				SELECT array_length(c.conkey, 1)
				FROM pg_constraint c
				JOIN pg_class t ON t.oid = c.conrelid
				WHERE t.relname = 'plugin_settings' AND c.contype = 'p'
				LIMIT 1
			), 0)
	`).Scan(&migration018Applied, &scopeHostIDCol, &encryptedConfigCol, &pkColCount)
	if err != nil {
		t.Fatalf("check 018_plugin_settings schema: %v", err)
	}
	if !migration018Applied || !scopeHostIDCol || !encryptedConfigCol || pkColCount != 2 {
		t.Fatalf("expected 018_plugin_settings.sql with scope_host_id, encrypted_config, and 2-col PK, got applied=%v scope=%v enc=%v pkCols=%d",
			migration018Applied, scopeHostIDCol, encryptedConfigCol, pkColCount)
	}

	// Verify 019_claude_empty_default_model.sql sets column default to '' and clears unconfigured default model.
	var migration019Applied bool
	var colDefault, rowAPIKey, rowDefaultModel string
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '019_claude_empty_default_model.sql'),
			COALESCE((SELECT column_default FROM information_schema.columns WHERE table_name='claude_config' AND column_name='default_model'), ''),
			COALESCE((SELECT api_key_enc FROM claude_config WHERE id = 'default'), ''),
			COALESCE((SELECT default_model FROM claude_config WHERE id = 'default'), '')
	`).Scan(&migration019Applied, &colDefault, &rowAPIKey, &rowDefaultModel)
	if err != nil {
		t.Fatalf("check 019_claude_empty_default_model schema: %v", err)
	}
	if !migration019Applied || (colDefault != "''::text" && colDefault != "''") {
		t.Fatalf("expected 019_claude_empty_default_model.sql with empty default_model column default, got applied=%v default=%q",
			migration019Applied, colDefault)
	}
	if rowAPIKey == "" && rowDefaultModel != "" {
		t.Fatalf("expected unconfigured default claude_config row to have empty default_model, got %q", rowDefaultModel)
	}

	// Verify 020_clean_plugin_copy.sql updates plugin descriptions and hostname_endpoints default disclaimer.
	var migration020Applied bool
	var looseleafDesc, looseleafNote, btDesc, disclaimerDefault string
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '020_clean_plugin_copy.sql'),
			COALESCE((SELECT short_desc FROM plugin_configs WHERE id = 'looseleaf-theme'), ''),
			COALESCE((SELECT disable_impact_note FROM plugin_configs WHERE id = 'looseleaf-theme'), ''),
			COALESCE((SELECT short_desc FROM plugin_configs WHERE id = 'bt-panel'), ''),
			COALESCE((SELECT column_default FROM information_schema.columns WHERE table_name='hostname_endpoints' AND column_name='single_point_disclaimer'), '')
	`).Scan(&migration020Applied, &looseleafDesc, &looseleafNote, &btDesc, &disclaimerDefault)
	if err != nil {
		t.Fatalf("check 020_clean_plugin_copy schema: %v", err)
	}
	if !migration020Applied {
		t.Fatal("expected 020_clean_plugin_copy.sql to be recorded in schema_migrations")
	}
	if strings.Contains(looseleafDesc, "shadcn/ui") || strings.Contains(looseleafNote, "shadcn/ui") {
		t.Fatalf("expected looseleaf-theme copy without shadcn/ui, got desc=%q note=%q", looseleafDesc, looseleafNote)
	}
	if strings.Contains(btDesc, "运行时提供方") || strings.Contains(btDesc, "经内核确认") {
		t.Fatalf("expected cleaned bt-panel short_desc, got %q", btDesc)
	}
	if !strings.Contains(disclaimerDefault, "主控单点观测") {
		t.Fatalf("expected hostname_endpoints.single_point_disclaimer default to contain '主控单点观测', got %q", disclaimerDefault)
	}

	// Verify 022_dns_tencentcloud_dnspod.sql expands dns_provider_accounts.provider CHECK constraint.
	var migration022Applied bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '022_dns_tencentcloud_dnspod.sql')
	`).Scan(&migration022Applied); err != nil {
		t.Fatalf("check 022_dns_tencentcloud_dnspod migration: %v", err)
	}
	if !migration022Applied {
		t.Fatal("expected 022_dns_tencentcloud_dnspod.sql to be recorded in schema_migrations")
	}

	tx022, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for 022 dns provider check: %v", err)
	}
	defer func() { _ = tx022.Rollback(ctx) }()
	for _, allowed := range []string{"tencentcloud", "dnspod"} {
		if _, err := tx022.Exec(ctx, `
			INSERT INTO dns_provider_accounts (id, provider, name)
			VALUES ($1, $2, $3)
		`, "test-db-dns-"+allowed, allowed, "Test "+allowed); err != nil {
			t.Fatalf("expected dns_provider_accounts to accept provider %q, got: %v", allowed, err)
		}
	}
	if _, err := tx022.Exec(ctx, `SAVEPOINT invalid_dns_provider`); err != nil {
		t.Fatalf("savepoint invalid_dns_provider: %v", err)
	}
	if _, err := tx022.Exec(ctx, `
		INSERT INTO dns_provider_accounts (id, provider, name)
		VALUES ('test-db-dns-invalid', 'invalid_provider', 'Invalid')
	`); err == nil {
		t.Fatal("expected dns_provider_accounts CHECK constraint to reject 'invalid_provider'")
	}
	if _, err := tx022.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_dns_provider`); err != nil {
		t.Fatalf("rollback savepoint invalid_dns_provider: %v", err)
	}
	if err := tx022.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx022: %v", err)
	}

	// Verify 026_certificates_acme_accounts.sql creates acme_accounts & dns_account_certificate_refs
	// with CHECK constraints and ON DELETE RESTRICT foreign key.
	var migration026CertsApplied, acmeTableExists, refsTableExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '026_certificates_acme_accounts.sql'),
			to_regclass('public.acme_accounts') IS NOT NULL,
			to_regclass('public.dns_account_certificate_refs') IS NOT NULL
	`).Scan(&migration026CertsApplied, &acmeTableExists, &refsTableExists)
	if err != nil {
		t.Fatalf("check 026_certificates_acme_accounts schema: %v", err)
	}
	if !migration026CertsApplied || !acmeTableExists || !refsTableExists {
		t.Fatalf("expected 026_certificates_acme_accounts.sql tables, got applied=%v acme=%v refs=%v",
			migration026CertsApplied, acmeTableExists, refsTableExists)
	}

	tx024, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for 024 check: %v", err)
	}
	defer func() { _ = tx024.Rollback(ctx) }()

	for _, provider := range []string{"letsencrypt", "letsencrypt_staging", "zerossl", "google", "custom"} {
		if _, err := tx024.Exec(ctx, `
			INSERT INTO acme_accounts (id, name, ca_provider, directory_url, email, account_key_enc)
			VALUES ($1, $2, $3, 'https://acme.example.test/directory', 'ops@example.com', 'v1:enc')
		`, "test-db-acme-"+provider, "Test "+provider, provider); err != nil {
			t.Fatalf("expected acme_accounts to accept ca_provider %q, got: %v", provider, err)
		}
	}
	if _, err := tx024.Exec(ctx, `SAVEPOINT invalid_acme_provider`); err != nil {
		t.Fatalf("savepoint invalid_acme_provider: %v", err)
	}
	if _, err := tx024.Exec(ctx, `
		INSERT INTO acme_accounts (id, name, ca_provider, directory_url, email, account_key_enc)
		VALUES ('test-db-acme-bad', 'Bad', 'unknown_ca', 'https://acme.example.test/directory', 'ops@example.com', 'v1:enc')
	`); err == nil {
		t.Fatal("expected acme_accounts CHECK constraint to reject 'unknown_ca'")
	}
	if _, err := tx024.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_acme_provider`); err != nil {
		t.Fatalf("rollback savepoint invalid_acme_provider: %v", err)
	}

	// Verify dns_account_certificate_refs FK ON DELETE RESTRICT prevents deleting referenced DNS account.
	if _, err := tx024.Exec(ctx, `
		INSERT INTO dns_provider_accounts (id, provider, name)
		VALUES ('test-db-dns-ref', 'cloudflare', 'Ref Test')
	`); err != nil {
		t.Fatalf("insert synthetic dns_provider_account: %v", err)
	}
	if _, err := tx024.Exec(ctx, `
		INSERT INTO dns_account_certificate_refs (account_id, certificate_id, certificate_name, usage)
		VALUES ('test-db-dns-ref', 'cert-ref-1', 'app.example.com', 'cname_delegation')
	`); err != nil {
		t.Fatalf("insert dns_account_certificate_refs: %v", err)
	}
	if _, err := tx024.Exec(ctx, `SAVEPOINT delete_referenced_dns`); err != nil {
		t.Fatalf("savepoint delete_referenced_dns: %v", err)
	}
	if _, err := tx024.Exec(ctx, `DELETE FROM dns_provider_accounts WHERE id = 'test-db-dns-ref'`); err == nil {
		t.Fatal("expected ON DELETE RESTRICT on dns_account_certificate_refs to block deleting referenced DNS account")
	}
	if _, err := tx024.Exec(ctx, `ROLLBACK TO SAVEPOINT delete_referenced_dns`); err != nil {
		t.Fatalf("rollback savepoint delete_referenced_dns: %v", err)
	}
	if err := tx024.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx024: %v", err)
	}

	// Verify 027_managed_certificates.sql creates managed_certificates and certificate_runs
	// with CHECK constraints, ON DELETE RESTRICT on acme_account_id, and ON DELETE CASCADE on runs.
	var migration027Applied, certsTableExists, runsTableExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '027_managed_certificates.sql'),
			to_regclass('public.managed_certificates') IS NOT NULL,
			to_regclass('public.certificate_runs') IS NOT NULL
	`).Scan(&migration027Applied, &certsTableExists, &runsTableExists)
	if err != nil {
		t.Fatalf("check 027_managed_certificates schema: %v", err)
	}
	if !migration027Applied || !certsTableExists || !runsTableExists {
		t.Fatalf("expected 027_managed_certificates.sql tables, got applied=%v certs=%v runs=%v",
			migration027Applied, certsTableExists, runsTableExists)
	}

	tx025, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for 025 check: %v", err)
	}
	defer func() { _ = tx025.Rollback(ctx) }()

	if _, err := tx025.Exec(ctx, `
		INSERT INTO acme_accounts (id, name, ca_provider, directory_url, email, account_key_enc)
		VALUES ('test-db-acme-025', 'ACME 025', 'letsencrypt', 'https://acme.example.test/directory', 'ops@example.com', 'v1:enc')
	`); err != nil {
		t.Fatalf("insert synthetic acme_account for 025: %v", err)
	}
	if _, err := tx025.Exec(ctx, `
		INSERT INTO managed_certificates (id, name, acme_account_id, domains_json, key_algorithm, validation_mode, status)
		VALUES ('test-db-cert-025', 'app.example.com', 'test-db-acme-025', '["app.example.com"]'::jsonb, 'ec256', 'direct', 'pending')
	`); err != nil {
		t.Fatalf("insert managed_certificate: %v", err)
	}

	// Invalid key_algorithm must fail CHECK constraint.
	if _, err := tx025.Exec(ctx, `SAVEPOINT invalid_key_algo`); err != nil {
		t.Fatalf("savepoint invalid_key_algo: %v", err)
	}
	if _, err := tx025.Exec(ctx, `
		UPDATE managed_certificates SET key_algorithm = 'ed25519' WHERE id = 'test-db-cert-025'
	`); err == nil {
		t.Fatal("expected managed_certificates CHECK constraint to reject 'ed25519'")
	}
	if _, err := tx025.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_key_algo`); err != nil {
		t.Fatalf("rollback savepoint invalid_key_algo: %v", err)
	}

	// ON DELETE RESTRICT must block deleting an ACME account referenced by a managed certificate.
	if _, err := tx025.Exec(ctx, `SAVEPOINT delete_referenced_acme`); err != nil {
		t.Fatalf("savepoint delete_referenced_acme: %v", err)
	}
	if _, err := tx025.Exec(ctx, `DELETE FROM acme_accounts WHERE id = 'test-db-acme-025'`); err == nil {
		t.Fatal("expected ON DELETE RESTRICT on managed_certificates.acme_account_id to block deleting referenced ACME account")
	}
	if _, err := tx025.Exec(ctx, `ROLLBACK TO SAVEPOINT delete_referenced_acme`); err != nil {
		t.Fatalf("rollback savepoint delete_referenced_acme: %v", err)
	}

	// certificate_runs must accept valid runs and cascade-delete when managed_certificate is deleted.
	if _, err := tx025.Exec(ctx, `
		INSERT INTO certificate_runs (id, certificate_id, action, trigger_source, actor, status, summary)
		VALUES ('test-db-run-025', 'test-db-cert-025', 'issue', 'manual', 'admin', 'success', 'issued')
	`); err != nil {
		t.Fatalf("insert certificate_run: %v", err)
	}
	if _, err := tx025.Exec(ctx, `DELETE FROM managed_certificates WHERE id = 'test-db-cert-025'`); err != nil {
		t.Fatalf("delete managed_certificate: %v", err)
	}
	var remainingRuns int
	if err := tx025.QueryRow(ctx, `SELECT COUNT(*) FROM certificate_runs WHERE id = 'test-db-run-025'`).Scan(&remainingRuns); err != nil {
		t.Fatalf("count remaining runs: %v", err)
	}
	if remainingRuns != 0 {
		t.Fatalf("expected certificate_runs ON DELETE CASCADE, got %d remaining", remainingRuns)
	}
	if err := tx025.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx025: %v", err)
	}

	// Verify 028_certificate_deploy_targets.sql creates certificate_deploy_targets with
	// target_type / status CHECK constraints and ON DELETE CASCADE on managed_certificate_id.
	var migration028Applied, targetsTableExists bool
	err = pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM schema_migrations WHERE version = '028_certificate_deploy_targets.sql'),
			to_regclass('public.certificate_deploy_targets') IS NOT NULL
	`).Scan(&migration028Applied, &targetsTableExists)
	if err != nil {
		t.Fatalf("check 028_certificate_deploy_targets schema: %v", err)
	}
	if !migration028Applied || !targetsTableExists {
		t.Fatalf("expected 028_certificate_deploy_targets.sql table, got applied=%v targets=%v",
			migration028Applied, targetsTableExists)
	}

	tx026, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx for 026 check: %v", err)
	}
	defer func() { _ = tx026.Rollback(ctx) }()

	if _, err := tx026.Exec(ctx, `
		INSERT INTO acme_accounts (id, name, ca_provider, directory_url, email, account_key_enc)
		VALUES ('test-db-acme-026', 'ACME 026', 'letsencrypt', 'https://acme.example.test/directory', 'ops@example.com', 'v1:enc')
	`); err != nil {
		t.Fatalf("insert synthetic acme_account for 026: %v", err)
	}
	if _, err := tx026.Exec(ctx, `
		INSERT INTO managed_certificates (id, name, acme_account_id, domains_json, key_algorithm, validation_mode, status)
		VALUES ('test-db-cert-026', 'deploy.example.com', 'test-db-acme-026', '["deploy.example.com"]'::jsonb, 'ec256', 'direct', 'issued')
	`); err != nil {
		t.Fatalf("insert synthetic managed_certificate for 026: %v", err)
	}

	for _, tt := range []string{"managed_host_file", "one_panel_site", "bt_panel_site"} {
		if _, err := tx026.Exec(ctx, `
			INSERT INTO certificate_deploy_targets (id, managed_certificate_id, name, enabled, target_type, host_id, config_json, status)
			VALUES ($1, 'test-db-cert-026', $2, TRUE, $3, 'host-026', '{}'::jsonb, 'idle')
		`, "test-db-tgt-"+tt, "Target "+tt, tt); err != nil {
			t.Fatalf("expected certificate_deploy_targets to accept target_type %q, got: %v", tt, err)
		}
	}
	for _, st := range []string{"idle", "synced", "pending_retry", "blocked_disconnected", "failed"} {
		if _, err := tx026.Exec(ctx, `
			UPDATE certificate_deploy_targets SET status = $1 WHERE id = 'test-db-tgt-managed_host_file'
		`, st); err != nil {
			t.Fatalf("expected certificate_deploy_targets to accept status %q, got: %v", st, err)
		}
	}

	if _, err := tx026.Exec(ctx, `SAVEPOINT invalid_target_type`); err != nil {
		t.Fatalf("savepoint invalid_target_type: %v", err)
	}
	if _, err := tx026.Exec(ctx, `
		INSERT INTO certificate_deploy_targets (id, managed_certificate_id, name, enabled, target_type, host_id)
		VALUES ('test-db-tgt-bad', 'test-db-cert-026', 'Bad', TRUE, 'webhook', 'host-026')
	`); err == nil {
		t.Fatal("expected certificate_deploy_targets CHECK constraint to reject invalid target_type")
	}
	if _, err := tx026.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_target_type`); err != nil {
		t.Fatalf("rollback savepoint invalid_target_type: %v", err)
	}

	if _, err := tx026.Exec(ctx, `SAVEPOINT invalid_target_status`); err != nil {
		t.Fatalf("savepoint invalid_target_status: %v", err)
	}
	if _, err := tx026.Exec(ctx, `
		UPDATE certificate_deploy_targets SET status = 'unknown_status' WHERE id = 'test-db-tgt-managed_host_file'
	`); err == nil {
		t.Fatal("expected certificate_deploy_targets CHECK constraint to reject invalid status")
	}
	if _, err := tx026.Exec(ctx, `ROLLBACK TO SAVEPOINT invalid_target_status`); err != nil {
		t.Fatalf("rollback savepoint invalid_target_status: %v", err)
	}

	// ON DELETE CASCADE must remove all targets when parent managed_certificate is deleted.
	if _, err := tx026.Exec(ctx, `DELETE FROM managed_certificates WHERE id = 'test-db-cert-026'`); err != nil {
		t.Fatalf("delete managed_certificate for 026 cascade: %v", err)
	}
	var remainingTargets int
	if err := tx026.QueryRow(ctx, `SELECT COUNT(*) FROM certificate_deploy_targets WHERE managed_certificate_id = 'test-db-cert-026'`).Scan(&remainingTargets); err != nil {
		t.Fatalf("count remaining targets: %v", err)
	}
	if remainingTargets != 0 {
		t.Fatalf("expected certificate_deploy_targets ON DELETE CASCADE, got %d remaining", remainingTargets)
	}
	if err := tx026.Rollback(ctx); err != nil {
		t.Fatalf("rollback tx026: %v", err)
	}
}
