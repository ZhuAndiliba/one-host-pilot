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
}
