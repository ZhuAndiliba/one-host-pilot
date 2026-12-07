package ohpd

import (
	"net/http"

	"one-host-pilot/backend/internal/protocol"
)

const certificatesPluginID = "certificates"

func init() {
	RegisterPlugin(certificatesPlugin{})
}

type certificatesPlugin struct{}

func (certificatesPlugin) Manifest() PluginManifest {
	return PluginManifest{
		ID:                certificatesPluginID,
		Name:              "自动证书",
		ShortDesc:         "多 CA 自动签发与续期 TLS 证书，共享 DNS 账号池并支持多目标安全下发",
		Category:          "security",
		CategoryLabel:     "安全",
		Scope:             PluginScopeGlobal,
		DefaultEnabled:    true,
		DisableImpactNote: "停用后隐藏顶层「自动证书」入口、阻断证书管理接口并暂停后台自动续期与补发；既有 ACME 账户、证书记录与目标主机证书文件全部保留。",
		Contributes: protocol.PluginContributions{
			NavItems: []string{"自动证书"},
		},
		SortOrder: 12,
		Author:    "One-Host Pilot",
		Version:   "1.0.0",
	}
}

func (certificatesPlugin) RegisterRoutes(mux *http.ServeMux, s *Server) {
	// All routes mount behind adminAuthMiddleware and are NEVER exposed on probeMux.
	mux.HandleFunc("GET /api/v1/certificates/acme-accounts", s.handleListACMEAccounts)
	mux.HandleFunc("POST /api/v1/certificates/acme-accounts", s.handleCreateACMEAccount)
	mux.HandleFunc("PUT /api/v1/certificates/acme-accounts/{id}", s.handleUpdateACMEAccount)
	mux.HandleFunc("DELETE /api/v1/certificates/acme-accounts/{id}", s.handleDeleteACMEAccount)

	mux.HandleFunc("GET /api/v1/certificates", s.handleListManagedCertificates)
	mux.HandleFunc("POST /api/v1/certificates", s.handleCreateManagedCertificate)
	mux.HandleFunc("POST /api/v1/certificates/verify-cname", s.handleVerifyCNAMEDelegation)
	mux.HandleFunc("GET /api/v1/certificates/{id}", s.handleGetManagedCertificate)
	mux.HandleFunc("PUT /api/v1/certificates/{id}", s.handleUpdateManagedCertificate)
	mux.HandleFunc("DELETE /api/v1/certificates/{id}", s.handleDeleteManagedCertificate)
	mux.HandleFunc("POST /api/v1/certificates/{id}/issue", s.handleIssueManagedCertificate)
	mux.HandleFunc("GET /api/v1/certificates/{id}/runs", s.handleListCertificateRuns)
	mux.HandleFunc("GET /api/v1/certificates/{id}/download", s.handleDownloadManagedCertificate)
	mux.HandleFunc("POST /api/v1/certificates/{id}/download", s.handleDownloadManagedCertificate)

	mux.HandleFunc("GET /api/v1/certificates/hosts/{hostId}/one-panel/options", s.handleCertificateOnePanelHostOptions)

	mux.HandleFunc("GET /api/v1/certificates/{id}/targets", s.handleListCertificateDeployTargets)
	mux.HandleFunc("POST /api/v1/certificates/{id}/targets", s.handleCreateCertificateDeployTarget)
	mux.HandleFunc("PUT /api/v1/certificates/{id}/targets/{targetId}", s.handleUpdateCertificateDeployTarget)
	mux.HandleFunc("DELETE /api/v1/certificates/{id}/targets/{targetId}", s.handleDeleteCertificateDeployTarget)
	mux.HandleFunc("POST /api/v1/certificates/{id}/deploy", s.handleDeployManagedCertificate)
	mux.HandleFunc("POST /api/v1/certificates/{id}/targets/{targetId}/deploy", s.handleDeployCertificateTarget)
	mux.HandleFunc("GET /api/v1/certificates/hosts/{hostId}/bt-panel/sites", s.handleListCertificateHostBtPanelSites)
}

func (certificatesPlugin) RuntimeProvider() RuntimeProvider {
	return nil
}
