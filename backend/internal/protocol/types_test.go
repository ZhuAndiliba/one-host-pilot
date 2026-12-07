package protocol

import (
	"encoding/json"
	"testing"
	"time"
)

func TestProbeMetricsNullPreservation(t *testing.T) {
	zero := 0.0
	cpu := 42.6
	m := ProbeMetrics{
		CPUPct:     &cpu,
		MemUsedGB:  nil, // missing metric MUST serialize as null, NOT 0
		MemTotalGB: Float64Ptr(8.0),
		Load1:      &zero, // explicit zero MUST serialize as 0
		DiskMaxPct: Float64Ptr(89.4),
		NetRxMbps:  Float64Ptr(18.2),
		NetTxMbps:  nil, // missing metric MUST serialize as null
		UptimeDays: Float64Ptr(47.3),
	}

	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal ProbeMetrics: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}

	if v, ok := decoded["net_tx_mbps"]; !ok || v != nil {
		t.Fatalf("expected net_tx_mbps to be explicit JSON null, got present=%v val=%#v", ok, v)
	}
	if v, ok := decoded["mem_used_gb"]; !ok || v != nil {
		t.Fatalf("expected mem_used_gb to be explicit JSON null, got present=%v val=%#v", ok, v)
	}
	if v, ok := decoded["load1"]; !ok || v != 0.0 {
		t.Fatalf("expected load1 to be 0.0, got present=%v val=%#v", ok, v)
	}

	var roundTrip ProbeMetrics
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("unmarshal ProbeMetrics: %v", err)
	}
	if roundTrip.NetTxMbps != nil {
		t.Fatalf("expected NetTxMbps nil after round-trip, got %v", *roundTrip.NetTxMbps)
	}
	if roundTrip.MemUsedGB != nil {
		t.Fatalf("expected MemUsedGB nil after round-trip, got %v", *roundTrip.MemUsedGB)
	}
	if roundTrip.Load1 == nil || *roundTrip.Load1 != 0.0 {
		t.Fatalf("expected Load1 == 0.0 after round-trip, got %v", roundTrip.Load1)
	}
}

func TestServerMetricsNullPreservation(t *testing.T) {
	sm := ServerMetrics{
		CPUPct:    Float64Ptr(12.5),
		NetTxMbps: nil,
	}
	raw, err := json.Marshal(sm)
	if err != nil {
		t.Fatalf("marshal ServerMetrics: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	if v, ok := decoded["netTxMbps"]; !ok || v != nil {
		t.Fatalf("expected netTxMbps explicit JSON null, got present=%v val=%#v", ok, v)
	}
	if v, ok := decoded["cpuPct"]; !ok || v != 12.5 {
		t.Fatalf("expected cpuPct 12.5, got present=%v val=%#v", ok, v)
	}
}

func TestProbeReportResponseZeroRemoteExecution(t *testing.T) {
	resp := ProbeReportResponse{
		OK:              true,
		NextIntervalSec: 15,
		ServerTime:      time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC),
		ProbeStatus:     ProbeStatusOnline,
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal ProbeReportResponse: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}

	allowed := map[string]bool{
		"ok":                true,
		"next_interval_sec": true,
		"server_time":       true,
		"probe_status":      true,
	}
	if len(decoded) != len(allowed) {
		t.Fatalf("unexpected key count in ProbeReportResponse: got %d (%v)", len(decoded), decoded)
	}
	for k := range decoded {
		if !allowed[k] {
			t.Fatalf("forbidden field %q in ProbeReportResponse", k)
		}
	}
}

func TestProbeReportRoundTrip(t *testing.T) {
	report := ProbeReport{
		HostID:        "hk-prod-01",
		CredentialID:  "cred_hk01_9f2a",
		ProbeVersion:  "0.1.0",
		BootID:        "7e1c4a90-0000-0000-0000-000000000001",
		Seq:           42,
		CollectedAt:   time.Date(2026, 12, 1, 7, 10, 0, 0, time.UTC),
		PayloadDigest: "sha256:abcdef",
		Metrics: ProbeMetrics{
			CPUPct:     Float64Ptr(33.3),
			MemUsedGB:  Float64Ptr(4.2),
			MemTotalGB: Float64Ptr(16.0),
			NetTxMbps:  nil,
		},
		Disks: []ProbeDisk{
			{
				MountPoint: "/",
				Device:     "/dev/vda1",
				FSType:     "ext4",
				UsedGB:     Float64Ptr(22.1),
				TotalGB:    Float64Ptr(100.0),
				UsedPct:    Float64Ptr(22.1),
				InodePct:   nil,
			},
		},
		Inventory: &ProbeInventory{
			SystemdUnits: []ProbeSystemdUnit{
				{Name: "nginx.service", ActiveState: "active", SubState: "running", Enabled: true, PID: IntPtr(1234)},
			},
			SSHPolicy: &ProbeSSHPolicy{
				Port:            22,
				PermitRootLogin: "prohibit-password",
				PubkeyAuth:      true,
			},
		},
	}

	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal ProbeReport: %v", err)
	}

	var decoded ProbeReport
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal ProbeReport: %v", err)
	}

	if decoded.HostID != report.HostID || decoded.Seq != report.Seq {
		t.Fatalf("unexpected decoded header: %+v", decoded)
	}
	if decoded.Metrics.NetTxMbps != nil {
		t.Fatalf("expected NetTxMbps nil")
	}
	if len(decoded.Disks) != 1 || decoded.Disks[0].InodePct != nil {
		t.Fatalf("expected 1 disk with nil inode_pct, got %+v", decoded.Disks)
	}
	if decoded.Inventory == nil || decoded.Inventory.SSHPolicy == nil || decoded.Inventory.SSHPolicy.Port != 22 {
		t.Fatalf("unexpected decoded inventory: %+v", decoded.Inventory)
	}
}

func TestPhase4ProtocolDTOs(t *testing.T) {
	inv := ProbeInventory{
		DockerContainers: []ProbeDockerContainer{
			{
				ID:             "abc123",
				Name:           "api-1",
				Image:          "ghcr.io/example/api:latest",
				ComposeProject: "myapp",
				ComposeService: "api",
				ComposeWorkdir: "/srv/myapp",
				State:          "running",
				Health:         "healthy",
			},
		},
		CollectorStatuses: map[string]CollectorState{
			"docker":   {Status: CollectorStatusOK},
			"firewall": {Status: CollectorStatusRestricted, Reason: "permission denied"},
		},
	}

	raw, err := json.Marshal(inv)
	if err != nil {
		t.Fatalf("marshal ProbeInventory: %v", err)
	}
	var decodedInv ProbeInventory
	if err := json.Unmarshal(raw, &decodedInv); err != nil {
		t.Fatalf("unmarshal ProbeInventory: %v", err)
	}
	if decodedInv.DockerContainers[0].ComposeService != "api" || decodedInv.DockerContainers[0].ComposeWorkdir != "/srv/myapp" {
		t.Fatalf("compose fields did not round-trip: %+v", decodedInv.DockerContainers[0])
	}
	if decodedInv.CollectorStatuses["firewall"].Status != CollectorStatusRestricted {
		t.Fatalf("collector_status did not round-trip: %+v", decodedInv.CollectorStatuses)
	}

	bundle := HostDetailBundle{
		HostID: "host-ubuntu-main",
		DockerContainers: []DockerContainer{
			{
				ID:             "abc123",
				Name:           "api-1",
				ComposeProject: "myapp",
				ComposeService: "api",
				ComposeWorkdir: "/srv/myapp",
			},
		},
		CollectorStatuses: map[string]CollectorState{
			"docker": {Status: CollectorStatusOK},
		},
	}
	bRaw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal HostDetailBundle: %v", err)
	}
	var bMap map[string]any
	if err := json.Unmarshal(bRaw, &bMap); err != nil {
		t.Fatalf("unmarshal bundle map: %v", err)
	}
	if _, ok := bMap["collectorStatus"]; !ok {
		t.Fatalf("expected collectorStatus key in HostDetailBundle JSON: %s", string(bRaw))
	}

	unitResp := SystemdUnitFileResponse{
		HostID:    "host-ubuntu-main",
		Unit:      "ohp-probe.service",
		Path:      "/etc/systemd/system/ohp-probe.service",
		Content:   "[Unit]\nDescription=test\n",
		Editable:  true,
		BackupDir: "/var/lib/ohp/backups/systemd",
	}
	uRaw, err := json.Marshal(unitResp)
	if err != nil {
		t.Fatalf("marshal SystemdUnitFileResponse: %v", err)
	}
	var uDec SystemdUnitFileResponse
	if err := json.Unmarshal(uRaw, &uDec); err != nil {
		t.Fatalf("unmarshal SystemdUnitFileResponse: %v", err)
	}
	if uDec.Unit != unitResp.Unit || !uDec.Editable || uDec.BackupDir != unitResp.BackupDir {
		t.Fatalf("unexpected SystemdUnitFileResponse: %+v", uDec)
	}

	actResp := HostActionResponse{
		OK:         true,
		Result:     AuditResultSuccess,
		Message:    "restarted",
		Output:     "ok",
		BackupPath: "/var/lib/ohp/backups/systemd/test.bak",
	}
	aRaw, err := json.Marshal(actResp)
	if err != nil {
		t.Fatalf("marshal HostActionResponse: %v", err)
	}
	var aMap map[string]any
	if err := json.Unmarshal(aRaw, &aMap); err != nil {
		t.Fatalf("unmarshal HostActionResponse map: %v", err)
	}
	if aMap["output"] != "ok" || aMap["backupPath"] != "/var/lib/ohp/backups/systemd/test.bak" {
		t.Fatalf("expected output & backupPath in HostActionResponse: %s", string(aRaw))
	}

	probeSite := ProbeNginxSite{
		Name:                  "app.example.org",
		Status:                "stopped",
		ConfigPath:            "/www/server/panel/vhost/nginx/app.example.org.conf",
		SSLCertificatePath:    "/etc/letsencrypt/live/app.example.org/fullchain.pem",
		SSLCertificateKeyPath: "/etc/letsencrypt/live/app.example.org/privkey.pem",
	}
	psRaw, err := json.Marshal(probeSite)
	if err != nil {
		t.Fatalf("marshal ProbeNginxSite: %v", err)
	}
	var psMap map[string]any
	if err := json.Unmarshal(psRaw, &psMap); err != nil {
		t.Fatalf("unmarshal ProbeNginxSite map: %v", err)
	}
	if psMap["config_path"] != probeSite.ConfigPath ||
		psMap["status"] != "stopped" ||
		psMap["ssl_certificate_path"] != probeSite.SSLCertificatePath ||
		psMap["ssl_certificate_key_path"] != probeSite.SSLCertificateKeyPath {
		t.Fatalf("unexpected ProbeNginxSite JSON: %s", string(psRaw))
	}

	emptyProbeSite := ProbeNginxSite{
		Name:   "plain.example.org",
		Status: "ok",
	}
	emptyPsRaw, err := json.Marshal(emptyProbeSite)
	if err != nil {
		t.Fatalf("marshal empty ProbeNginxSite: %v", err)
	}
	var emptyPsMap map[string]any
	if err := json.Unmarshal(emptyPsRaw, &emptyPsMap); err != nil {
		t.Fatalf("unmarshal empty ProbeNginxSite map: %v", err)
	}
	if _, exists := emptyPsMap["ssl_certificate_path"]; exists {
		t.Fatalf("expected ssl_certificate_path omitted when empty: %s", string(emptyPsRaw))
	}
	if _, exists := emptyPsMap["ssl_certificate_key_path"]; exists {
		t.Fatalf("expected ssl_certificate_key_path omitted when empty: %s", string(emptyPsRaw))
	}

	apiSite := NginxSite{
		ID:                    "nginx-app",
		Name:                  "app.example.org",
		Status:                "stopped",
		ConfigPath:            "/www/server/panel/vhost/nginx/app.example.org.conf",
		SSLCertificatePath:    "/etc/letsencrypt/live/app.example.org/fullchain.pem",
		SSLCertificateKeyPath: "/etc/letsencrypt/live/app.example.org/privkey.pem",
	}
	asRaw, err := json.Marshal(apiSite)
	if err != nil {
		t.Fatalf("marshal NginxSite: %v", err)
	}
	var asMap map[string]any
	if err := json.Unmarshal(asRaw, &asMap); err != nil {
		t.Fatalf("unmarshal NginxSite map: %v", err)
	}
	if asMap["configPath"] != apiSite.ConfigPath ||
		asMap["status"] != "stopped" ||
		asMap["sslCertificatePath"] != apiSite.SSLCertificatePath ||
		asMap["sslCertificateKeyPath"] != apiSite.SSLCertificateKeyPath {
		t.Fatalf("unexpected NginxSite JSON: %s", string(asRaw))
	}

	emptyAPISite := NginxSite{
		ID:     "nginx-plain",
		Name:   "plain.example.org",
		Status: "ok",
	}
	emptyAsRaw, err := json.Marshal(emptyAPISite)
	if err != nil {
		t.Fatalf("marshal empty NginxSite: %v", err)
	}
	var emptyAsMap map[string]any
	if err := json.Unmarshal(emptyAsRaw, &emptyAsMap); err != nil {
		t.Fatalf("unmarshal empty NginxSite map: %v", err)
	}
	if _, exists := emptyAsMap["sslCertificatePath"]; exists {
		t.Fatalf("expected sslCertificatePath omitted when empty: %s", string(emptyAsRaw))
	}
	if _, exists := emptyAsMap["sslCertificateKeyPath"]; exists {
		t.Fatalf("expected sslCertificateKeyPath omitted when empty: %s", string(emptyAsRaw))
	}
}

func TestPhase6BtPanelDTOs(t *testing.T) {
	binding := BtPanelBinding{
		HostID:        "host-ubuntu-main",
		Bound:         true,
		PanelURL:      "http://127.0.0.1:8888",
		APIKeyMasked:  "abcd...wxyz",
		SkipTLSVerify: false,
		BtVersion:     "9.0.0",
		LastStatus:    "ok",
		LastCheckedAt: "2026-12-01T12:00:00Z",
	}
	bRaw, err := json.Marshal(binding)
	if err != nil {
		t.Fatalf("marshal BtPanelBinding: %v", err)
	}
	var bMap map[string]any
	if err := json.Unmarshal(bRaw, &bMap); err != nil {
		t.Fatalf("unmarshal BtPanelBinding map: %v", err)
	}
	if _, hasRawKey := bMap["apiKey"]; hasRawKey {
		t.Fatalf("security violation: BtPanelBinding must never serialize raw apiKey: %s", string(bRaw))
	}
	if bMap["apiKeyMasked"] != "abcd...wxyz" || bMap["bound"] != true {
		t.Fatalf("unexpected BtPanelBinding JSON: %s", string(bRaw))
	}

	overview := BtPanelOverview{
		Binding: binding,
		System: &BtSystemInfo{
			System:        "Ubuntu 20.04.6 LTS",
			Version:       "9.0.0",
			MemTotalMB:    Float64Ptr(23996),
			MemRealUsedMB: nil,
		},
		Sites:         []BtSite{{ID: 1, Name: "example.com", Status: "1", ProjectType: "PHP"}},
		FirewallRules: []BtFirewallRule{{ID: 2, Port: "5432", Protocol: "tcp", Types: "accept", Source: "0.0.0.0/0", PS: "PgSQL数据库端口放行", Status: "1"}},
		Crontabs:      []BtCrontab{{ID: 3, Name: "backup", Type: "day", Cycle: "每天 03:00", Status: "1"}},
		Databases:     []BtDatabase{{ID: 4, Name: "app_db", Username: "app", Type: "MySQL", BackupCount: 2}},
		FetchedAt:     "2026-12-01T12:00:01Z",
		Warnings:      []string{},
	}
	oRaw, err := json.Marshal(overview)
	if err != nil {
		t.Fatalf("marshal BtPanelOverview: %v", err)
	}
	var oDec BtPanelOverview
	if err := json.Unmarshal(oRaw, &oDec); err != nil {
		t.Fatalf("unmarshal BtPanelOverview: %v", err)
	}
	if oDec.System == nil || oDec.System.MemRealUsedMB != nil || len(oDec.FirewallRules) != 1 || oDec.FirewallRules[0].PS != "PgSQL数据库端口放行" {
		t.Fatalf("unexpected BtPanelOverview round-trip: %+v", oDec)
	}

	actResp := BtPanelActionResponse{
		OK:      true,
		Result:  AuditResultSuccess,
		Message: "done",
		Output:  "ok",
	}
	aRaw, err := json.Marshal(actResp)
	if err != nil {
		t.Fatalf("marshal BtPanelActionResponse: %v", err)
	}
	var aMap map[string]any
	if err := json.Unmarshal(aRaw, &aMap); err != nil {
		t.Fatalf("unmarshal BtPanelActionResponse: %v", err)
	}
	if aMap["ok"] != true || aMap["result"] != "success" {
		t.Fatalf("unexpected BtPanelActionResponse JSON: %s", string(aRaw))
	}
}

func TestPhase7DockerV2DTOs(t *testing.T) {
	logsResp := DockerLogsResponse{
		HostID:    "host-ubuntu-main",
		Container: "api-1",
		Tail:      200,
		Lines:     []string{"line 1", "line 2"},
		FetchedAt: "2026-12-01T13:50:00Z",
	}
	lRaw, err := json.Marshal(logsResp)
	if err != nil {
		t.Fatalf("marshal DockerLogsResponse: %v", err)
	}
	var lDec DockerLogsResponse
	if err := json.Unmarshal(lRaw, &lDec); err != nil {
		t.Fatalf("unmarshal DockerLogsResponse: %v", err)
	}
	if lDec.Container != "api-1" || lDec.Tail != 200 || len(lDec.Lines) != 2 {
		t.Fatalf("unexpected DockerLogsResponse: %+v", lDec)
	}

	inspect := DockerInspectSummary{
		HostID:             "host-ubuntu-main",
		Container:          "api-1",
		ID:                 "abc123def456",
		Image:              "ghcr.io/example/api:latest",
		State:              "running",
		Status:             "Up 3 days",
		StartedAt:          "2026-11-28T00:00:00Z",
		RestartCount:       1,
		RestartPolicy:      "unless-stopped",
		Networks:           []string{"bridge"},
		Ports:              []string{"127.0.0.1:8080->8080/tcp"},
		Mounts:             []DockerMount{{Type: "bind", Source: "/srv/data", Destination: "/data", RW: true}},
		EnvKeys:            []string{"NODE_ENV", "PORT"},
		ComposeProject:     "myapp",
		ComposeService:     "api",
		ComposeWorkdir:     "/srv/myapp",
		ComposeConfigFiles: []string{"/srv/myapp/docker-compose.yml"},
	}
	iRaw, err := json.Marshal(inspect)
	if err != nil {
		t.Fatalf("marshal DockerInspectSummary: %v", err)
	}
	var iMap map[string]any
	if err := json.Unmarshal(iRaw, &iMap); err != nil {
		t.Fatalf("unmarshal DockerInspectSummary map: %v", err)
	}
	if _, hasRawEnv := iMap["env"]; hasRawEnv {
		t.Fatalf("security violation: DockerInspectSummary must not have raw env field: %s", string(iRaw))
	}
	if iMap["restartPolicy"] != "unless-stopped" || iMap["composeProject"] != "myapp" {
		t.Fatalf("unexpected DockerInspectSummary JSON: %s", string(iRaw))
	}

	cfResp := ComposeFileResponse{
		HostID:    "host-ubuntu-main",
		Project:   "myapp",
		Path:      "/srv/myapp/docker-compose.yml",
		Content:   "services:\n  api:\n    image: nginx\n",
		Editable:  true,
		BackupDir: "/var/lib/ohp/backups/compose",
	}
	cRaw, err := json.Marshal(cfResp)
	if err != nil {
		t.Fatalf("marshal ComposeFileResponse: %v", err)
	}
	var cDec ComposeFileResponse
	if err := json.Unmarshal(cRaw, &cDec); err != nil {
		t.Fatalf("unmarshal ComposeFileResponse: %v", err)
	}
	if cDec.Project != "myapp" || !cDec.Editable || cDec.BackupDir != "/var/lib/ohp/backups/compose" {
		t.Fatalf("unexpected ComposeFileResponse: %+v", cDec)
	}

	updResp := UpdateComposeFileResponse{
		OK:         true,
		Project:    "myapp",
		Path:       "/srv/myapp/docker-compose.yml",
		BackupPath: "/var/lib/ohp/backups/compose/myapp.bak",
		Applied:    true,
		Message:    "updated",
		Output:     "ok",
	}
	uRaw, err := json.Marshal(updResp)
	if err != nil {
		t.Fatalf("marshal UpdateComposeFileResponse: %v", err)
	}
	var uMap map[string]any
	if err := json.Unmarshal(uRaw, &uMap); err != nil {
		t.Fatalf("unmarshal UpdateComposeFileResponse map: %v", err)
	}
	if uMap["ok"] != true || uMap["applied"] != true || uMap["backupPath"] != "/var/lib/ohp/backups/compose/myapp.bak" {
		t.Fatalf("unexpected UpdateComposeFileResponse JSON: %s", string(uRaw))
	}
}

func TestPhase8ProviderAndDiscoveryDTOs(t *testing.T) {
	proj := BtProject{
		ID:          1,
		Name:        "p",
		ProjectType: "Node",
		Path:        "/www/wwwroot/p",
		RunStatus:   "running",
		Port:        "3000",
		RunCmd:      "npm run start",
		Domains:     []string{"p.example.com"},
		PS:          "Node service",
		Addtime:     "2026-11-01 00:00:00",
	}
	ov := BtPanelOverview{
		Sites:         []BtSite{},
		Projects:      []BtProject{proj},
		FirewallRules: []BtFirewallRule{},
		Crontabs:      []BtCrontab{},
		Databases:     []BtDatabase{},
		Warnings:      []string{},
	}
	ovRaw, err := json.Marshal(ov)
	if err != nil {
		t.Fatalf("marshal BtPanelOverview with projects: %v", err)
	}
	var ovDec BtPanelOverview
	if err := json.Unmarshal(ovRaw, &ovDec); err != nil {
		t.Fatalf("unmarshal BtPanelOverview: %v", err)
	}
	if len(ovDec.Projects) != 1 || ovDec.Projects[0].Name != "p" || ovDec.Projects[0].ProjectType != "Node" {
		t.Fatalf("unexpected projects in BtPanelOverview: %+v", ovDec.Projects)
	}

	logsResp := BtProjectLogsResponse{
		HostID:      "host-ubuntu-main",
		Project:     "p",
		ProjectType: "Node",
		Tail:        100,
		Lines:       []string{"server listening on 3000"},
		FetchedAt:   "2026-12-01T16:30:00Z",
	}
	lRaw, err := json.Marshal(logsResp)
	if err != nil {
		t.Fatalf("marshal BtProjectLogsResponse: %v", err)
	}
	var lDec BtProjectLogsResponse
	if err := json.Unmarshal(lRaw, &lDec); err != nil {
		t.Fatalf("unmarshal BtProjectLogsResponse: %v", err)
	}
	if lDec.Project != "p" || lDec.ProjectType != "Node" || len(lDec.Lines) != 1 {
		t.Fatalf("unexpected BtProjectLogsResponse: %+v", lDec)
	}

	inst := DeploymentInstance{
		ID:             "inst-bt-p",
		ServiceID:      "svc-bt-p",
		HostID:         "host-ubuntu-main",
		RuntimeType:    "bt-project",
		TargetObjectID: "p",
		ManagedBy:      "bt-panel",
		ProviderMeta:   map[string]string{"projectType": "Node", "port": "3000"},
	}
	iRaw, err := json.Marshal(inst)
	if err != nil {
		t.Fatalf("marshal DeploymentInstance: %v", err)
	}
	var iMap map[string]any
	if err := json.Unmarshal(iRaw, &iMap); err != nil {
		t.Fatalf("unmarshal DeploymentInstance map: %v", err)
	}
	if iMap["managedBy"] != "bt-panel" || iMap["runtimeType"] != "bt-project" {
		t.Fatalf("unexpected DeploymentInstance JSON: %s", string(iRaw))
	}

	syncResp := DiscoverySyncResponse{
		OK:                true,
		HostID:            "host-ubuntu-main",
		ProjectsUpserted:  7,
		ServicesUpserted:  9,
		InstancesUpserted: 15,
		DomainsUpserted:   2,
		EndpointsUpserted: 7,
		LinkedEndpoints:   5,
		Warnings:          []string{},
		SyncedAt:          "2026-12-01T16:30:01Z",
	}
	sRaw, err := json.Marshal(syncResp)
	if err != nil {
		t.Fatalf("marshal DiscoverySyncResponse: %v", err)
	}
	var sDec DiscoverySyncResponse
	if err := json.Unmarshal(sRaw, &sDec); err != nil {
		t.Fatalf("unmarshal DiscoverySyncResponse: %v", err)
	}
	if !sDec.OK || sDec.InstancesUpserted != 15 || sDec.LinkedEndpoints != 5 {
		t.Fatalf("unexpected DiscoverySyncResponse: %+v", sDec)
	}
}

func TestPhase9SettingsAndCredentialDTOs(t *testing.T) {
	cred := HostCredentialSummary{
		CredentialID: "cred_1",
		HostID:       "host-ubuntu-main",
		Label:        "primary",
		CreatedAt:    "2026-12-01T00:00:00Z",
		LastUsedAt:   "2026-12-02T01:00:00Z",
		Active:       true,
	}
	cRaw, err := json.Marshal(cred)
	if err != nil {
		t.Fatalf("marshal HostCredentialSummary: %v", err)
	}
	var cMap map[string]any
	if err := json.Unmarshal(cRaw, &cMap); err != nil {
		t.Fatalf("unmarshal HostCredentialSummary map: %v", err)
	}
	if _, hasToken := cMap["token"]; hasToken {
		t.Fatalf("security violation: HostCredentialSummary must never have token field: %s", string(cRaw))
	}
	if _, hasHash := cMap["tokenHash"]; hasHash {
		t.Fatalf("security violation: HostCredentialSummary must never have tokenHash field: %s", string(cRaw))
	}

	ps := PluginSettingsDTO{
		PluginID:      "claude",
		Config:        map[string]string{"baseUrl": "https://api.anthropic.com", "model": "claude-sonnet-4-5"},
		SecretsMasked: map[string]string{"apiKey": "sk-a...9999"},
		UpdatedBy:     "admin",
		UpdatedAt:     "2026-12-02T01:30:00Z",
	}
	pRaw, err := json.Marshal(ps)
	if err != nil {
		t.Fatalf("marshal PluginSettingsDTO: %v", err)
	}
	var pMap map[string]any
	if err := json.Unmarshal(pRaw, &pMap); err != nil {
		t.Fatalf("unmarshal PluginSettingsDTO map: %v", err)
	}
	if _, hasRawSecrets := pMap["secrets"]; hasRawSecrets {
		t.Fatalf("security violation: PluginSettingsDTO must never have raw secrets field: %s", string(pRaw))
	}

	ki := KernelInfoResponse{
		Version:                "0.2.0",
		MasterPublicKey:        "ssh-ed25519 AAAA... ohp-master@one-host-pilot",
		AddPubkeyCommand:       "mkdir -p ~/.ssh ...",
		StaleThresholdSec:      120,
		DisconnectThresholdSec: 180,
		ReportIntervalSec:      15,
		AvailableArtifacts:     []string{"ohp-probe-linux-amd64", "ohp-probe-linux-arm64"},
		ListenAddr:             "127.0.0.1:18090",
	}
	kRaw, err := json.Marshal(ki)
	if err != nil {
		t.Fatalf("marshal KernelInfoResponse: %v", err)
	}
	var kDec KernelInfoResponse
	if err := json.Unmarshal(kRaw, &kDec); err != nil {
		t.Fatalf("unmarshal KernelInfoResponse: %v", err)
	}
	if kDec.StaleThresholdSec != 120 || len(kDec.AvailableArtifacts) != 2 {
		t.Fatalf("unexpected KernelInfoResponse: %+v", kDec)
	}
}

func TestPhase10AuthDTOs(t *testing.T) {
	status := AuthStatusResponse{
		AuthEnabled:   true,
		Authenticated: false,
	}
	sRaw, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal AuthStatusResponse: %v", err)
	}
	var sMap map[string]any
	if err := json.Unmarshal(sRaw, &sMap); err != nil {
		t.Fatalf("unmarshal AuthStatusResponse map: %v", err)
	}
	if sMap["authEnabled"] != true || sMap["authenticated"] != false {
		t.Fatalf("unexpected AuthStatusResponse JSON: %s", string(sRaw))
	}
	if _, hasExp := sMap["expiresAt"]; hasExp {
		t.Fatalf("expected expiresAt omitted when empty: %s", string(sRaw))
	}

	loginResp := AuthLoginResponse{
		OK:            true,
		Authenticated: true,
		ExpiresAt:     "2026-12-09T02:00:00Z",
		Message:       "登录成功",
	}
	lRaw, err := json.Marshal(loginResp)
	if err != nil {
		t.Fatalf("marshal AuthLoginResponse: %v", err)
	}
	var lDec AuthLoginResponse
	if err := json.Unmarshal(lRaw, &lDec); err != nil {
		t.Fatalf("unmarshal AuthLoginResponse: %v", err)
	}
	if !lDec.OK || !lDec.Authenticated || lDec.ExpiresAt != loginResp.ExpiresAt {
		t.Fatalf("unexpected AuthLoginResponse round-trip: %+v", lDec)
	}

	actReq := HostActionRequest{
		Actor:           "admin",
		TargetType:      "firewall",
		TargetLabel:     "18091/tcp",
		ActionCode:      "ufw_allow",
		Params:          map[string]string{"port": "18091", "proto": "tcp", "comment": "OH Pilot probe"},
		ViaConfirmation: true,
	}
	aRaw, err := json.Marshal(actReq)
	if err != nil {
		t.Fatalf("marshal HostActionRequest with Params: %v", err)
	}
	var aDec HostActionRequest
	if err := json.Unmarshal(aRaw, &aDec); err != nil {
		t.Fatalf("unmarshal HostActionRequest: %v", err)
	}
	if aDec.Params["port"] != "18091" || aDec.Params["proto"] != "tcp" || aDec.Params["comment"] != "OH Pilot probe" {
		t.Fatalf("unexpected HostActionRequest Params round-trip: %+v", aDec.Params)
	}
}

func TestPhase12RemoteSSHDTOs(t *testing.T) {
	cfg := HostSSHConfig{
		HostID:      "host-ubuntu-main",
		IsLocalHost: true,
		SSHHost:     "10.0.0.10",
		SSHPort:     22,
		SSHUser:     "root",
	}
	cRaw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal HostSSHConfig: %v", err)
	}
	var cMap map[string]any
	if err := json.Unmarshal(cRaw, &cMap); err != nil {
		t.Fatalf("unmarshal HostSSHConfig map: %v", err)
	}
	if cMap["isLocalHost"] != true {
		t.Fatalf("expected isLocalHost=true: %s", string(cRaw))
	}

	// isLocalHost=false MUST be explicitly serialized (never omitted via omitempty)
	// so containerized ohpd never triggers frontend undefined fallbacks.
	remoteCfg := HostSSHConfig{
		HostID:      "host-ubuntu-main",
		IsLocalHost: false,
		SSHHost:     "host.docker.internal",
		SSHPort:     22,
		SSHUser:     "root",
	}
	rRaw, err := json.Marshal(remoteCfg)
	if err != nil {
		t.Fatalf("marshal remote HostSSHConfig: %v", err)
	}
	var rMap map[string]any
	if err := json.Unmarshal(rRaw, &rMap); err != nil {
		t.Fatalf("unmarshal remote HostSSHConfig map: %v", err)
	}
	val, exists := rMap["isLocalHost"]
	if !exists || val != false {
		t.Fatalf("expected explicit isLocalHost=false in JSON, got exists=%v val=%v raw=%s", exists, val, string(rRaw))
	}

	ki := KernelInfoResponse{
		Version:               "0.2.0",
		DefaultProbeServerURL: "http://203.0.113.10:19114",
	}
	kRaw, err := json.Marshal(ki)
	if err != nil {
		t.Fatalf("marshal KernelInfoResponse: %v", err)
	}
	var kMap map[string]any
	if err := json.Unmarshal(kRaw, &kMap); err != nil {
		t.Fatalf("unmarshal KernelInfoResponse map: %v", err)
	}
	if kMap["defaultProbeServerUrl"] != "http://203.0.113.10:19114" {
		t.Fatalf("expected defaultProbeServerUrl: %s", string(kRaw))
	}

	tResp := TestHostSSHResponse{
		OK:             true,
		HostID:         "host-kra",
		SSHTarget:      "root@1.2.3.4:22",
		RemoteHostname: "krA",
		RemoteOS:       "Ubuntu 22.04",
		RemoteArch:     "x86_64",
		LatencyMs:      42,
		Message:        "SSH 连通成功",
		TestedAt:       "2026-12-02T03:15:00Z",
	}
	tRaw, err := json.Marshal(tResp)
	if err != nil {
		t.Fatalf("marshal TestHostSSHResponse: %v", err)
	}
	var tDec TestHostSSHResponse
	if err := json.Unmarshal(tRaw, &tDec); err != nil {
		t.Fatalf("unmarshal TestHostSSHResponse: %v", err)
	}
	if !tDec.OK || tDec.RemoteArch != "x86_64" || tDec.LatencyMs != 42 {
		t.Fatalf("unexpected TestHostSSHResponse: %+v", tDec)
	}

	instResp := RemoteInstallProbeResponse{
		OK:           true,
		HostID:       "host-kra",
		CredentialID: "cred_kra_1",
		ServerURL:    "http://203.0.113.10:19114",
		Message:      "安装完成",
		Output:       "ok",
	}
	iRaw, err := json.Marshal(instResp)
	if err != nil {
		t.Fatalf("marshal RemoteInstallProbeResponse: %v", err)
	}
	var iMap map[string]any
	if err := json.Unmarshal(iRaw, &iMap); err != nil {
		t.Fatalf("unmarshal RemoteInstallProbeResponse map: %v", err)
	}
	if _, hasToken := iMap["token"]; hasToken {
		t.Fatalf("security violation: RemoteInstallProbeResponse must not expose raw token: %s", string(iRaw))
	}
	if iMap["credentialId"] != "cred_kra_1" || iMap["serverUrl"] != "http://203.0.113.10:19114" {
		t.Fatalf("unexpected RemoteInstallProbeResponse JSON: %s", string(iRaw))
	}
}
