package ohpd

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

// ============================================================================
// Local RFC 8555 TLS Mock CA (Real JWS, EAB HS256, DNS-01 & Real x509 Signing)
// ============================================================================

type mockACMEOrder struct {
	ID          string
	Identifiers []struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	}
	AuthzIDs []string
	Status   string
	CertID   string
}

type mockACMEAuthz struct {
	ID         string
	Domain     string
	Wildcard   bool
	Status     string
	ChalID     string
	ChalToken  string
	ChalStatus string
}

type mockACMEServer struct {
	t           *testing.T
	ts          *httptest.Server
	caCert      *x509.Certificate
	caKey       *ecdsa.PrivateKey
	caCertPEM   []byte
	requireEAB  bool
	expectedKID string
	expectedMAC []byte
	omitLastSAN bool

	mu               sync.Mutex
	seq              int64
	accounts         map[string]bool
	orders           map[string]*mockACMEOrder
	authzs           map[string]*mockACMEAuthz
	certsPEM         map[string][]byte
	eabVerifiedCount int
	orderCount       int
	nowFn            func() time.Time
	failNewOrderErr  string
	onAcceptHook     func(domain string, wildcard bool, token string) error
}

func (m *mockACMEServer) setNowFn(fn func() time.Time) {
	m.mu.Lock()
	m.nowFn = fn
	m.mu.Unlock()
}

func (m *mockACMEServer) setFailNewOrder(msg string) {
	m.mu.Lock()
	m.failNewOrderErr = msg
	m.mu.Unlock()
}

func (m *mockACMEServer) getOrderCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.orderCount
}

func newMockACMEServer(t *testing.T) *mockACMEServer {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate mock CA key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName:   "Mock RFC8555 Intermediate CA",
			Organization: []string{"OHP Test CA"},
		},
		NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create mock CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse mock CA cert: %v", err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	m := &mockACMEServer{
		t:         t,
		caCert:    caCert,
		caKey:     caKey,
		caCertPEM: caPEM,
		accounts:  make(map[string]bool),
		orders:    make(map[string]*mockACMEOrder),
		authzs:    make(map[string]*mockACMEAuthz),
		certsPEM:  make(map[string][]byte),
	}
	m.ts = httptest.NewTLSServer(http.HandlerFunc(m.serveHTTP))
	t.Cleanup(m.ts.Close)
	return m
}

func (m *mockACMEServer) directoryURL() string {
	return m.ts.URL + "/directory"
}

func (m *mockACMEServer) httpClient() *http.Client {
	return m.ts.Client()
}

func (m *mockACMEServer) nextNonce() string {
	n := atomic.AddInt64(&m.seq, 1)
	return fmt.Sprintf("mock-nonce-%d", n)
}

type jwsEnvelope struct {
	Protected string `json:"protected"`
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func decodeJWS(r *http.Request) (protected map[string]any, payload []byte, env jwsEnvelope, err error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, nil, env, err
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, nil, env, err
	}
	protBytes, err := base64.RawURLEncoding.DecodeString(env.Protected)
	if err != nil {
		return nil, nil, env, err
	}
	if err := json.Unmarshal(protBytes, &protected); err != nil {
		return nil, nil, env, err
	}
	if env.Payload != "" {
		payload, err = base64.RawURLEncoding.DecodeString(env.Payload)
		if err != nil {
			return nil, nil, env, err
		}
	}
	return protected, payload, env, nil
}

func (m *mockACMEServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Replay-Nonce", m.nextNonce())
	base := m.ts.URL

	switch {
	case r.URL.Path == "/directory":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"newNonce":   base + "/new-nonce",
			"newAccount": base + "/new-account",
			"newOrder":   base + "/new-order",
			"meta": map[string]any{
				"termsOfService":          base + "/tos",
				"externalAccountRequired": m.requireEAB,
			},
		})
		return

	case r.URL.Path == "/new-nonce":
		w.WriteHeader(http.StatusOK)
		return

	case r.URL.Path == "/new-account":
		prot, payload, _, err := decodeJWS(r)
		if err != nil {
			http.Error(w, "bad jws: "+err.Error(), http.StatusBadRequest)
			return
		}
		var req struct {
			TermsOfServiceAgreed   bool         `json:"termsOfServiceAgreed"`
			Contact                []string     `json:"contact"`
			ExternalAccountBinding *jwsEnvelope `json:"externalAccountBinding"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			http.Error(w, "bad payload: "+err.Error(), http.StatusBadRequest)
			return
		}
		if m.requireEAB {
			if req.ExternalAccountBinding == nil {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":   "urn:ietf:params:acme:error:externalAccountRequired",
					"detail": "external account binding required",
				})
				return
			}
			eab := req.ExternalAccountBinding
			eabProtRaw, err := base64.RawURLEncoding.DecodeString(eab.Protected)
			if err != nil {
				http.Error(w, "bad eab protected", http.StatusForbidden)
				return
			}
			var eabProt struct {
				Alg string `json:"alg"`
				KID string `json:"kid"`
				URL string `json:"url"`
			}
			_ = json.Unmarshal(eabProtRaw, &eabProt)
			if eabProt.Alg != "HS256" || eabProt.KID != m.expectedKID || eabProt.URL != base+"/new-account" {
				http.Error(w, fmt.Sprintf("eab header mismatch: %+v", eabProt), http.StatusForbidden)
				return
			}
			mac := hmac.New(sha256.New, m.expectedMAC)
			_, _ = mac.Write([]byte(eab.Protected + "." + eab.Payload))
			expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
			if !hmac.Equal([]byte(eab.Signature), []byte(expectedSig)) {
				http.Error(w, "eab hmac signature mismatch", http.StatusForbidden)
				return
			}
			// Verify EAB payload matches the account JWK from outer protected header.
			eabJWKBytes, _ := base64.RawURLEncoding.DecodeString(eab.Payload)
			outerJWKBytes, _ := json.Marshal(prot["jwk"])
			var aMap, bMap map[string]any
			_ = json.Unmarshal(eabJWKBytes, &aMap)
			_ = json.Unmarshal(outerJWKBytes, &bMap)
			if aMap["kty"] != bMap["kty"] || aMap["x"] != bMap["x"] || aMap["y"] != bMap["y"] {
				http.Error(w, "eab payload does not match account jwk", http.StatusForbidden)
				return
			}
			m.mu.Lock()
			m.eabVerifiedCount++
			m.mu.Unlock()
		}

		id := fmt.Sprintf("acct-%d", atomic.AddInt64(&m.seq, 1))
		acctURL := base + "/acct/" + id
		m.mu.Lock()
		m.accounts[acctURL] = true
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", acctURL)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "valid",
			"contact": req.Contact,
			"orders":  acctURL + "/orders",
		})
		return

	case r.URL.Path == "/new-order":
		_, payload, _, err := decodeJWS(r)
		if err != nil {
			http.Error(w, "bad jws", http.StatusBadRequest)
			return
		}
		var req struct {
			Identifiers []struct {
				Type  string `json:"type"`
				Value string `json:"value"`
			} `json:"identifiers"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			http.Error(w, "bad order payload", http.StatusBadRequest)
			return
		}

		m.mu.Lock()
		m.orderCount++
		failOrderMsg := m.failNewOrderErr
		if failOrderMsg != "" {
			m.mu.Unlock()
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":   "urn:ietf:params:acme:error:caa",
				"detail": failOrderMsg,
			})
			return
		}
		orderID := fmt.Sprintf("ord-%d", atomic.AddInt64(&m.seq, 1))
		ord := &mockACMEOrder{
			ID:          orderID,
			Identifiers: req.Identifiers,
			Status:      "pending",
		}
		authzURLs := make([]string, 0, len(req.Identifiers))
		for _, ident := range req.Identifiers {
			azID := fmt.Sprintf("az-%d", atomic.AddInt64(&m.seq, 1))
			chID := fmt.Sprintf("ch-%d", atomic.AddInt64(&m.seq, 1))
			dom := ident.Value
			wc := false
			if strings.HasPrefix(dom, "*.") {
				wc = true
				dom = strings.TrimPrefix(dom, "*.")
			}
			m.authzs[azID] = &mockACMEAuthz{
				ID:         azID,
				Domain:     dom,
				Wildcard:   wc,
				Status:     "pending",
				ChalID:     chID,
				ChalToken:  fmt.Sprintf("tok-%s-%s", azID, strings.ReplaceAll(dom, ".", "-")),
				ChalStatus: "pending",
			}
			ord.AuthzIDs = append(ord.AuthzIDs, azID)
			authzURLs = append(authzURLs, base+"/authz/"+azID)
		}
		m.orders[orderID] = ord
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", base+"/order/"+orderID)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":         ord.Status,
			"expires":        time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			"identifiers":    ord.Identifiers,
			"authorizations": authzURLs,
			"finalize":       base + "/finalize/" + orderID,
		})
		return

	case strings.HasPrefix(r.URL.Path, "/authz/"):
		azID := strings.TrimPrefix(r.URL.Path, "/authz/")
		m.mu.Lock()
		az, ok := m.authzs[azID]
		m.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"identifier": map[string]any{"type": "dns", "value": az.Domain},
			"status":     az.Status,
			"wildcard":   az.Wildcard,
			"expires":    time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			"challenges": []map[string]any{
				{
					"type":   "dns-01",
					"url":    base + "/chal/" + az.ChalID,
					"token":  az.ChalToken,
					"status": az.ChalStatus,
				},
			},
		})
		return

	case strings.HasPrefix(r.URL.Path, "/chal/"):
		chID := strings.TrimPrefix(r.URL.Path, "/chal/")
		m.mu.Lock()
		var target *mockACMEAuthz
		for _, az := range m.authzs {
			if az.ChalID == chID {
				target = az
				break
			}
		}
		hook := m.onAcceptHook
		m.mu.Unlock()
		if target == nil {
			http.NotFound(w, r)
			return
		}
		if hook != nil {
			if err := hook(target.Domain, target.Wildcard, target.ChalToken); err != nil {
				m.mu.Lock()
				target.ChalStatus = "invalid"
				target.Status = "invalid"
				m.mu.Unlock()
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":   "urn:ietf:params:acme:error:dns",
					"detail": err.Error(),
				})
				return
			}
		}
		m.mu.Lock()
		target.ChalStatus = "valid"
		target.Status = "valid"
		// Check if parent order is now ready.
		for _, ord := range m.orders {
			allValid := true
			for _, aid := range ord.AuthzIDs {
				if m.authzs[aid].Status != "valid" {
					allValid = false
					break
				}
			}
			if allValid && ord.Status == "pending" {
				ord.Status = "ready"
			}
		}
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type":   "dns-01",
			"url":    base + "/chal/" + target.ChalID,
			"token":  target.ChalToken,
			"status": target.ChalStatus,
		})
		return

	case strings.HasPrefix(r.URL.Path, "/order/"):
		orderID := strings.TrimPrefix(r.URL.Path, "/order/")
		m.mu.Lock()
		ord, ok := m.orders[orderID]
		m.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		authzURLs := make([]string, 0, len(ord.AuthzIDs))
		for _, aid := range ord.AuthzIDs {
			authzURLs = append(authzURLs, base+"/authz/"+aid)
		}
		resp := map[string]any{
			"status":         ord.Status,
			"expires":        time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			"identifiers":    ord.Identifiers,
			"authorizations": authzURLs,
			"finalize":       base + "/finalize/" + orderID,
		}
		if ord.CertID != "" {
			resp["certificate"] = base + "/cert/" + ord.CertID
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return

	case strings.HasPrefix(r.URL.Path, "/finalize/"):
		orderID := strings.TrimPrefix(r.URL.Path, "/finalize/")
		_, payload, _, err := decodeJWS(r)
		if err != nil {
			http.Error(w, "bad jws", http.StatusBadRequest)
			return
		}
		var req struct {
			CSR string `json:"csr"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			http.Error(w, "bad finalize payload", http.StatusBadRequest)
			return
		}
		csrDER, err := base64.RawURLEncoding.DecodeString(req.CSR)
		if err != nil {
			http.Error(w, "bad csr b64", http.StatusBadRequest)
			return
		}
		csr, err := x509.ParseCertificateRequest(csrDER)
		if err != nil || csr.CheckSignature() != nil {
			http.Error(w, "invalid csr signature", http.StatusBadRequest)
			return
		}

		sans := append([]string{}, csr.DNSNames...)
		if m.omitLastSAN && len(sans) > 1 {
			sans = sans[:len(sans)-1]
		} else if m.omitLastSAN && len(sans) == 1 {
			sans = []string{"unrelated.other.test"}
		}

		serial := big.NewInt(atomic.AddInt64(&m.seq, 1000))
		notBefore := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
		m.mu.Lock()
		if m.nowFn != nil {
			notBefore = m.nowFn().UTC()
		}
		m.mu.Unlock()
		notAfter := notBefore.Add(90 * 24 * time.Hour)
		leafTmpl := &x509.Certificate{
			SerialNumber: serial,
			Subject:      pkix.Name{CommonName: sans[0]},
			DNSNames:     sans,
			NotBefore:    notBefore,
			NotAfter:     notAfter,
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, m.caCert, csr.PublicKey, m.caKey)
		if err != nil {
			http.Error(w, "sign leaf cert failed: "+err.Error(), http.StatusInternalServerError)
			return
		}
		leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
		chainPEM := append(leafPEM, m.caCertPEM...)

		certID := fmt.Sprintf("cert-%d", atomic.AddInt64(&m.seq, 1))
		m.mu.Lock()
		ord := m.orders[orderID]
		ord.Status = "valid"
		ord.CertID = certID
		m.certsPEM[certID] = chainPEM
		authzURLs := make([]string, 0, len(ord.AuthzIDs))
		for _, aid := range ord.AuthzIDs {
			authzURLs = append(authzURLs, base+"/authz/"+aid)
		}
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":         "valid",
			"expires":        time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			"identifiers":    ord.Identifiers,
			"authorizations": authzURLs,
			"finalize":       base + "/finalize/" + orderID,
			"certificate":    base + "/cert/" + certID,
		})
		return

	case strings.HasPrefix(r.URL.Path, "/cert/"):
		certID := strings.TrimPrefix(r.URL.Path, "/cert/")
		m.mu.Lock()
		pemBytes, ok := m.certsPEM[certID]
		m.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		_, _ = w.Write(pemBytes)
		return
	}

	http.NotFound(w, r)
}

// ============================================================================
// Local Multi-Provider Mock DNS HTTP Server (Real Wire Protocols for All 4!)
// ============================================================================

type mockDNSRecord struct {
	ID      string
	ZoneID  string
	Domain  string
	FQDN    string
	RR      string
	Type    string
	Content string
}

type mockMultiDNSHTTPServer struct {
	ts           *httptest.Server
	zones        map[string]string // domain -> zoneID
	mu           sync.Mutex
	seq          uint64
	records      map[string]mockDNSRecord
	createdCount int
	deletedCount int
}

func newMockMultiDNSHTTPServer(t *testing.T, zones map[string]string) *mockMultiDNSHTTPServer {
	t.Helper()
	m := &mockMultiDNSHTTPServer{
		zones:   zones,
		seq:     100,
		records: make(map[string]mockDNSRecord),
	}
	m.ts = httptest.NewServer(http.HandlerFunc(m.serveHTTP))
	t.Cleanup(m.ts.Close)
	return m
}

func (m *mockMultiDNSHTTPServer) txtValues(fqdn string) []string {
	target := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
	m.mu.Lock()
	defer m.mu.Unlock()
	var vals []string
	for _, r := range m.records {
		if r.Type == "TXT" && strings.EqualFold(r.FQDN, target) {
			vals = append(vals, r.Content)
		}
	}
	return vals
}

func (m *mockMultiDNSHTTPServer) stats() (remaining, created, deleted int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.records), m.createdCount, m.deletedCount
}

func (m *mockMultiDNSHTTPServer) providerFactory() DNSProviderFactory {
	return func(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error) {
		switch kind {
		case dnsprovider.ProviderCloudflare:
			c, err := dnsprovider.NewCloudflareClient(creds.CloudflareAPIToken)
			if err != nil {
				return nil, err
			}
			c.BaseURL = m.ts.URL + "/cf"
			return c, nil
		case dnsprovider.ProviderAliyun:
			c, err := dnsprovider.NewAliyunClient(creds.AliyunAccessKeyID, creds.AliyunAccessKeySecret)
			if err != nil {
				return nil, err
			}
			c.DNSBaseURL = m.ts.URL + "/aliyun"
			c.DomainBaseURL = m.ts.URL + "/aliyun"
			return c, nil
		case dnsprovider.ProviderTencentCloud:
			c, err := dnsprovider.NewTencentCloudClient(creds.TencentCloudSecretID, creds.TencentCloudSecretKey)
			if err != nil {
				return nil, err
			}
			c.BaseURL = m.ts.URL + "/tc"
			return c, nil
		case dnsprovider.ProviderDNSPod:
			c, err := dnsprovider.NewDNSPodClient(creds.DNSPodTokenID, creds.DNSPodToken)
			if err != nil {
				return nil, err
			}
			c.BaseURL = m.ts.URL + "/dnspod"
			return c, nil
		default:
			return nil, fmt.Errorf("unsupported provider %s", kind)
		}
	}
}

func (m *mockMultiDNSHTTPServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	// ---- Cloudflare REST API v4 ----
	case strings.HasPrefix(r.URL.Path, "/cf/zones"):
		rest := strings.TrimPrefix(r.URL.Path, "/cf/zones")
		if rest == "" && r.Method == http.MethodGet {
			list := []map[string]any{}
			for dom, zid := range m.zones {
				list = append(list, map[string]any{"id": zid, "name": dom, "status": "active"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": list, "result_info": map[string]any{"total_pages": 1}})
			return
		}
		parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
		if len(parts) >= 2 && parts[1] == "dns_records" {
			zid := parts[0]
			if r.Method == http.MethodPost {
				var body struct {
					Type    string `json:"type"`
					Name    string `json:"name"`
					Content string `json:"content"`
					TTL     int    `json:"ttl"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				m.mu.Lock()
				id := fmt.Sprintf("cfrec-%d", atomic.AddUint64(&m.seq, 1))
				fqdn := strings.TrimSuffix(strings.ToLower(body.Name), ".")
				m.records[id] = mockDNSRecord{ID: id, ZoneID: zid, FQDN: fqdn, Type: body.Type, Content: body.Content}
				m.createdCount++
				m.mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": true,
					"result":  map[string]any{"id": id, "type": body.Type, "name": fqdn, "content": body.Content, "ttl": body.TTL},
				})
				return
			}
			if r.Method == http.MethodDelete && len(parts) == 3 {
				recID := parts[2]
				m.mu.Lock()
				if _, exists := m.records[recID]; exists {
					delete(m.records, recID)
					m.deletedCount++
				}
				m.mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"id": recID}})
				return
			}
		}

	// ---- Aliyun Alidns RPC ----
	case strings.HasPrefix(r.URL.Path, "/aliyun"):
		q := r.URL.Query()
		switch q.Get("Action") {
		case "DescribeDomains":
			doms := []map[string]any{}
			for dom, zid := range m.zones {
				doms = append(doms, map[string]any{"DomainId": zid, "DomainName": dom})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalCount": len(doms),
				"Domains":    map[string]any{"Domain": doms},
			})
			return
		case "QueryDomainList":
			_ = json.NewEncoder(w).Encode(map[string]any{"TotalItemNum": 0, "Data": map[string]any{"Domain": []any{}}})
			return
		case "AddDomainRecord":
			dom := strings.ToLower(q.Get("DomainName"))
			rr := q.Get("RR")
			val := q.Get("Value")
			m.mu.Lock()
			id := fmt.Sprintf("alirec-%d", atomic.AddUint64(&m.seq, 1))
			m.records[id] = mockDNSRecord{
				ID: id, Domain: dom, RR: rr, FQDN: dnsprovider.BuildFQDN(rr, dom),
				Type: q.Get("Type"), Content: val,
			}
			m.createdCount++
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"RecordId": id})
			return
		case "DeleteDomainRecord":
			recID := q.Get("RecordId")
			m.mu.Lock()
			if _, exists := m.records[recID]; exists {
				delete(m.records, recID)
				m.deletedCount++
			}
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"RecordId": recID})
			return
		}

	// ---- TencentCloud DNSPod API 3.0 (TC3 JSON) ----
	case strings.HasPrefix(r.URL.Path, "/tc"):
		action := r.Header.Get("X-TC-Action")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch action {
		case "DescribeDomainList":
			doms := []map[string]any{}
			for dom, zid := range m.zones {
				numID, _ := strconv.ParseUint(zid, 10, 64)
				if numID == 0 {
					numID = 1001
				}
				doms = append(doms, map[string]any{"DomainId": numID, "Name": dom, "Status": "ENABLE"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"DomainCountInfo": map[string]any{"AllTotal": len(doms)},
					"DomainList":      doms,
				},
			})
			return
		case "CreateRecord":
			dom := strings.ToLower(fmt.Sprint(body["Domain"]))
			rr := fmt.Sprint(body["SubDomain"])
			val := fmt.Sprint(body["Value"])
			recType := fmt.Sprint(body["RecordType"])
			m.mu.Lock()
			numID := atomic.AddUint64(&m.seq, 1)
			id := strconv.FormatUint(numID, 10)
			m.records[id] = mockDNSRecord{
				ID: id, Domain: dom, RR: rr, FQDN: dnsprovider.BuildFQDN(rr, dom),
				Type: recType, Content: val,
			}
			m.createdCount++
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"RecordId": numID}})
			return
		case "DeleteRecord":
			recID := fmt.Sprintf("%.0f", body["RecordId"].(float64))
			m.mu.Lock()
			if _, exists := m.records[recID]; exists {
				delete(m.records, recID)
				m.deletedCount++
			}
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"RequestId": "req-del"}})
			return
		}

	// ---- Legacy DNSPod Token Form API ----
	case strings.HasPrefix(r.URL.Path, "/dnspod/"):
		_ = r.ParseForm()
		action := strings.TrimPrefix(r.URL.Path, "/dnspod/")
		switch action {
		case "Domain.List":
			doms := []map[string]any{}
			for dom, zid := range m.zones {
				doms = append(doms, map[string]any{"id": zid, "name": dom, "status": "enable"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  map[string]any{"code": "1", "message": "ok"},
				"info":    map[string]any{"domain_total": len(doms)},
				"domains": doms,
			})
			return
		case "Record.Create":
			dom := strings.ToLower(strings.TrimSpace(r.FormValue("domain")))
			if dom == "" {
				zid := strings.TrimSpace(r.FormValue("domain_id"))
				for zDom, zID := range m.zones {
					if zID == zid {
						dom = zDom
						break
					}
				}
			}
			rr := r.FormValue("sub_domain")
			val := r.FormValue("value")
			recType := r.FormValue("record_type")
			m.mu.Lock()
			id := strconv.FormatUint(atomic.AddUint64(&m.seq, 1), 10)
			m.records[id] = mockDNSRecord{
				ID: id, Domain: dom, RR: rr, FQDN: dnsprovider.BuildFQDN(rr, dom),
				Type: recType, Content: val,
			}
			m.createdCount++
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": map[string]any{"code": "1", "message": "ok"},
				"record": map[string]any{"id": id},
			})
			return
		case "Record.Remove":
			recID := r.FormValue("record_id")
			m.mu.Lock()
			if _, exists := m.records[recID]; exists {
				delete(m.records, recID)
				m.deletedCount++
			}
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"code": "1", "message": "ok"}})
			return
		}
	}

	http.NotFound(w, r)
}

func parseLeafAndKeyFromEncrypted(t *testing.T, secretKeyHex, fullchainEnc, privkeyEnc string) (*x509.Certificate, crypto.Signer, int) {
	t.Helper()
	key, err := btpanel.ParseSecretKey(secretKeyHex)
	if err != nil {
		t.Fatalf("parse secret key: %v", err)
	}
	if !strings.HasPrefix(fullchainEnc, "v1:") || strings.Contains(fullchainEnc, "BEGIN CERTIFICATE") {
		t.Fatalf("fullchain must be encrypted at rest, got %q", fullchainEnc)
	}
	if !strings.HasPrefix(privkeyEnc, "v1:") || strings.Contains(privkeyEnc, "PRIVATE KEY") {
		t.Fatalf("privkey must be encrypted at rest, got %q", privkeyEnc)
	}
	fullchainPEM, err := btpanel.DecryptAPIKey(key, fullchainEnc)
	if err != nil {
		t.Fatalf("decrypt fullchain: %v", err)
	}
	privkeyPEM, err := btpanel.DecryptAPIKey(key, privkeyEnc)
	if err != nil {
		t.Fatalf("decrypt privkey: %v", err)
	}

	var certs []*x509.Certificate
	rest := []byte(fullchainPEM)
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		c, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			t.Fatalf("parse cert block: %v", err)
		}
		certs = append(certs, c)
	}
	if len(certs) < 2 {
		t.Fatalf("expected fullchain with leaf+CA (>=2 certs), got %d", len(certs))
	}

	kBlk, _ := pem.Decode([]byte(privkeyPEM))
	if kBlk == nil {
		t.Fatal("privkey PEM decode failed")
	}
	parsedKey, err := x509.ParsePKCS8PrivateKey(kBlk.Bytes)
	if err != nil {
		t.Fatalf("parse pkcs8 key: %v", err)
	}
	signer, ok := parsedKey.(crypto.Signer)
	if !ok {
		t.Fatal("decrypted private key is not crypto.Signer")
	}
	return certs[0], signer, len(certs)
}

func TestACMEEngine_IssueAlgorithmsSANsWildcardAndEAB(t *testing.T) {
	// 1. ECDSA P-256 + Multi-SAN + Wildcard via Cloudflare real HTTP client
	t.Run("EC256_Wildcard_MultiSAN_Cloudflare", func(t *testing.T) {
		ca := newMockACMEServer(t)
		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"example.com": "cf-zone-1"})

		srv, store, headers := newCertificatesTestServer(t)
		srv.SetACMEHTTPClient(ca.httpClient())
		srv.SetDNSProviderFactory(dnsSrv.providerFactory())
		srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
			return dnsSrv.txtValues(host), nil
		})
		ca.onAcceptHook = func(domain string, _ bool, _ string) error {
			if len(dnsSrv.txtValues("_acme-challenge."+domain)) == 0 {
				return fmt.Errorf("TXT record missing when Accept called for %s", domain)
			}
			return nil
		}

		// Create Custom ACME account pointing to local HTTPS Mock CA.
		acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			Name:         "Mock LE CA",
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: ca.directoryURL(),
			Email:        "le@example.com",
		}, headers)
		if acmeRec.Code != http.StatusCreated {
			t.Fatalf("create acme account: %d %s", acmeRec.Code, acmeRec.Body.String())
		}
		var acmeResp protocol.ACMEAccountMutationResponse
		_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

		const cfToken = "cf-secret-token-should-never-leak-9988"
		dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:           "cloudflare",
			Name:               "Mock CF",
			CloudflareAPIToken: cfToken,
		}, headers)
		var dnsResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                "Wildcard Multi-SAN",
			ACMEAccountID:       acmeResp.Account.ID,
			Domains:             []string{"example.com", "*.example.com", "api.example.com"},
			KeyAlgorithm:        protocol.CertKeyAlgoEC256,
			DefaultDNSAccountID: dnsResp.Account.ID,
		}, headers)
		if certRec.Code != http.StatusCreated {
			t.Fatalf("create cert: %d %s", certRec.Code, certRec.Body.String())
		}
		var certResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
		certID := certResp.Certificate.ID

		issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{
			Actor: "tester",
		}, headers)
		if issueRec.Code != http.StatusOK {
			t.Fatalf("issue cert failed: %d %s", issueRec.Code, issueRec.Body.String())
		}
		if strings.Contains(issueRec.Body.String(), "PRIVATE KEY") || strings.Contains(issueRec.Body.String(), cfToken) {
			t.Fatalf("issue HTTP response leaked secret material: %s", issueRec.Body.String())
		}

		var issueResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(issueRec.Body.Bytes(), &issueResp)
		if !issueResp.OK || issueResp.Certificate == nil || issueResp.Certificate.Status != protocol.ManagedCertStatusIssued || !issueResp.Certificate.HasCertificate {
			t.Fatalf("unexpected issued cert DTO: %+v", issueResp)
		}
		if issueResp.Certificate.DaysLeft == nil || *issueResp.Certificate.DaysLeft < 85 {
			t.Fatalf("expected ~90 daysLeft, got %+v", issueResp.Certificate.DaysLeft)
		}

		// Verify all 3 TXT records were written and cleaned up via defer (0 remaining!).
		rem, created, deleted := dnsSrv.stats()
		if rem != 0 || created != 3 || deleted != 3 {
			t.Fatalf("expected 3 TXT created & 3 deleted with 0 remaining, got rem=%d created=%d deleted=%d", rem, created, deleted)
		}

		// Verify encrypted storage & real ECDSA P-256 keypair + SAN coverage.
		stored, _ := store.GetManagedCertificate(context.Background(), certID)
		leaf, signer, chainLen := parseLeafAndKeyFromEncrypted(t, testPluginSecretKeyHex, stored.FullchainPEMEnc, stored.PrivkeyPEMEnc)
		if chainLen != 2 {
			t.Fatalf("expected chain len 2, got %d", chainLen)
		}
		ecKey, ok := signer.(*ecdsa.PrivateKey)
		if !ok || ecKey.Curve != elliptic.P256() {
			t.Fatalf("expected ECDSA P-256 private key, got %T", signer)
		}
		if !leaf.PublicKey.(*ecdsa.PublicKey).Equal(&ecKey.PublicKey) {
			t.Fatal("leaf cert public key does not match private key")
		}
		if len(leaf.DNSNames) != 3 {
			t.Fatalf("expected 3 SANs, got %v", leaf.DNSNames)
		}

		// Verify ACME account recorded registration URI.
		acctStored, _ := store.GetACMEAccount(context.Background(), acmeResp.Account.ID)
		if acctStored.Status != protocol.ACMEAccountStatusRegistered || acctStored.AccountURI == "" {
			t.Fatalf("expected registered ACME account URI, got %+v", acctStored)
		}
	})

	// 2. RSA 2048 + ZeroSSL RFC 8555 EAB verification + Aliyun real HTTP client
	t.Run("RSA2048_EAB_Aliyun", func(t *testing.T) {
		rawMAC := []byte("0123456789abcdef0123456789abcdef")
		b64MAC := base64.RawURLEncoding.EncodeToString(rawMAC)

		ca := newMockACMEServer(t)
		ca.requireEAB = true
		ca.expectedKID = "eab-kid-zerossl-test"
		ca.expectedMAC = rawMAC

		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"ali.test": "ali-zone-1"})

		srv, store, headers := newCertificatesTestServer(t)
		srv.SetACMEHTTPClient(ca.httpClient())
		srv.SetDNSProviderFactory(dnsSrv.providerFactory())
		srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
			return dnsSrv.txtValues(host), nil
		})

		acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			Name:         "Mock EAB CA",
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: ca.directoryURL(),
			Email:        "eab@ali.test",
			EABKID:       ca.expectedKID,
			EABHMACKey:   b64MAC,
		}, headers)
		if acmeRec.Code != http.StatusCreated {
			t.Fatalf("create EAB acme account: %d %s", acmeRec.Code, acmeRec.Body.String())
		}
		var acmeResp protocol.ACMEAccountMutationResponse
		_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

		dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:              "aliyun",
			Name:                  "Mock Aliyun",
			AliyunAccessKeyID:     "LTAI5tMockAliKey",
			AliyunAccessKeySecret: "MockAliSecretShouldNotLeak",
		}, headers)
		var dnsResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                "RSA2048 EAB",
			ACMEAccountID:       acmeResp.Account.ID,
			Domains:             []string{"app.ali.test"},
			KeyAlgorithm:        protocol.CertKeyAlgoRSA2048,
			DefaultDNSAccountID: dnsResp.Account.ID,
		}, headers)
		var certResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

		issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
		if issueRec.Code != http.StatusOK {
			t.Fatalf("issue EAB cert failed: %d %s", issueRec.Code, issueRec.Body.String())
		}
		if strings.Contains(issueRec.Body.String(), b64MAC) {
			t.Fatalf("EAB HMAC key leaked in response: %s", issueRec.Body.String())
		}
		if ca.eabVerifiedCount != 1 {
			t.Fatalf("expected Mock CA to verify EAB HS256 once, got %d", ca.eabVerifiedCount)
		}
		rem, created, deleted := dnsSrv.stats()
		if rem != 0 || created != 1 || deleted != 1 {
			t.Fatalf("expected Aliyun TXT cleanup, got rem=%d created=%d deleted=%d", rem, created, deleted)
		}

		stored, _ := store.GetManagedCertificate(context.Background(), certResp.Certificate.ID)
		_, signer, _ := parseLeafAndKeyFromEncrypted(t, testPluginSecretKeyHex, stored.FullchainPEMEnc, stored.PrivkeyPEMEnc)
		rsaKey, ok := signer.(*rsa.PrivateKey)
		if !ok || rsaKey.N.BitLen() != 2048 {
			t.Fatalf("expected RSA 2048 key, got %T", signer)
		}
	})

	// 3. RSA 4096 + TencentCloud API 3.0 real HTTP client + DNSPod legacy propagation retry
	t.Run("RSA4096_TencentCloud_And_DNSPod_Retry", func(t *testing.T) {
		ca := newMockACMEServer(t)
		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{
			"tc.test": "2001",
			"dp.test": "3001",
		})

		srv, store, headers := newCertificatesTestServer(t)
		srv.SetACMEHTTPClient(ca.httpClient())
		srv.SetDNSProviderFactory(dnsSrv.providerFactory())

		var lookupCalls int32
		srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
			// Simulate DNS propagation delay: first poll misses, second poll hits (zero sleep!).
			if atomic.AddInt32(&lookupCalls, 1) == 1 {
				return nil, nil
			}
			return dnsSrv.txtValues(host), nil
		})

		acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			Name:         "Mock Custom CA",
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: ca.directoryURL(),
			Email:        "tc@tc.test",
		}, headers)
		var acmeResp protocol.ACMEAccountMutationResponse
		_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

		tcRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:              "tencentcloud",
			Name:                  "Mock TC",
			TencentCloudSecretID:  "AKIDMockTC",
			TencentCloudSecretKey: "MockTCSecret",
		}, headers)
		var tcResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(tcRec.Body.Bytes(), &tcResp)

		dpRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:      "dnspod",
			Name:          "Mock DNSPod",
			DNSPodTokenID: "456789",
			DNSPodToken:   "MockDNSPodSecret",
		}, headers)
		var dpResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(dpRec.Body.Bytes(), &dpResp)

		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                "RSA4096 Multi-Provider",
			ACMEAccountID:       acmeResp.Account.ID,
			Domains:             []string{"web.tc.test", "edge.dp.test"},
			KeyAlgorithm:        protocol.CertKeyAlgoRSA4096,
			DefaultDNSAccountID: tcResp.Account.ID,
			ValidationRules: []protocol.CertificateDomainValidationRule{
				{
					Domain:       "edge.dp.test",
					Mode:         protocol.CertValidationModeDirect,
					DNSAccountID: dpResp.Account.ID,
				},
			},
		}, headers)
		var certResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

		issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
		if issueRec.Code != http.StatusOK {
			t.Fatalf("issue RSA4096 multi-provider failed: %d %s", issueRec.Code, issueRec.Body.String())
		}
		if atomic.LoadInt32(&lookupCalls) < 3 {
			t.Fatalf("expected propagation retry on first lookup (>=3 total lookups for 2 domains), got %d", atomic.LoadInt32(&lookupCalls))
		}
		rem, created, deleted := dnsSrv.stats()
		if rem != 0 || created != 2 || deleted != 2 {
			t.Fatalf("expected TC+DNSPod cleanup, got rem=%d created=%d deleted=%d", rem, created, deleted)
		}

		stored, _ := store.GetManagedCertificate(context.Background(), certResp.Certificate.ID)
		_, signer, _ := parseLeafAndKeyFromEncrypted(t, testPluginSecretKeyHex, stored.FullchainPEMEnc, stored.PrivkeyPEMEnc)
		rsaKey, ok := signer.(*rsa.PrivateKey)
		if !ok || rsaKey.N.BitLen() != 4096 {
			t.Fatalf("expected RSA 4096 key, got %T", signer)
		}
	})
}

func TestACMEEngine_CNAMEDelegationMatchAndMismatch(t *testing.T) {
	ca := newMockACMEServer(t)
	// DNS account ONLY owns delegate.cn — NOT external.org!
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"delegate.cn": "cf-zone-del"})

	srv, _, headers := newCertificatesTestServer(t)
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Mock CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "del@delegate.cn",
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Delegate CF",
		CloudflareAPIToken: "cf-delegate-token",
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                 "Delegated External Domain",
		ACMEAccountID:        acmeResp.Account.ID,
		Domains:              []string{"shop.external.org"},
		ValidationMode:       protocol.CertValidationModeCNAMEDelegation,
		DefaultDNSAccountID:  dnsResp.Account.ID,
		DelegationTargetFQDN: "_acme-challenge.shop.delegate.cn",
	}, headers)
	if certRec.Code != http.StatusCreated {
		t.Fatalf("create delegated cert: %d %s", certRec.Code, certRec.Body.String())
	}
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
	certID := certResp.Certificate.ID

	// 1. Mismatched CNAME -> MUST fail fast before ACME order or DNS writes, with exact guidance.
	srv.SetCNAMELookup(func(_ context.Context, _ string) (string, error) {
		return "wrong.target.net.", nil
	})
	failRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
	if failRec.Code != http.StatusBadRequest && failRec.Code != http.StatusConflict && failRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected error status on CNAME mismatch, got %d: %s", failRec.Code, failRec.Body.String())
	}
	if !strings.Contains(failRec.Body.String(), "_acme-challenge.shop.external.org CNAME _acme-challenge.shop.delegate.cn") {
		t.Fatalf("expected exact CNAME guidance in error response: %s", failRec.Body.String())
	}
	if ca.orderCount != 0 {
		t.Fatalf("expected 0 ACME orders on CNAME pre-check mismatch, got %d", ca.orderCount)
	}
	_, created, _ := dnsSrv.stats()
	if created != 0 {
		t.Fatalf("expected 0 DNS writes on CNAME pre-check mismatch, got %d", created)
	}

	// 2. Matched CNAME -> writes TXT to delegate.cn target, succeeds, and cleans up!
	srv.SetCNAMELookup(func(_ context.Context, host string) (string, error) {
		if strings.EqualFold(strings.TrimSuffix(host, "."), "_acme-challenge.shop.external.org") {
			return "_acme-challenge.shop.delegate.cn.", nil
		}
		return "", fmt.Errorf("unexpected host %s", host)
	})
	var checkedTargetTXT bool
	ca.onAcceptHook = func(_ string, _ bool, _ string) error {
		if len(dnsSrv.txtValues("_acme-challenge.shop.delegate.cn")) > 0 {
			checkedTargetTXT = true
			return nil
		}
		return fmt.Errorf("delegated TXT missing at _acme-challenge.shop.delegate.cn")
	}

	okRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected CNAME-delegated issuance to succeed, got %d: %s", okRec.Code, okRec.Body.String())
	}
	if !checkedTargetTXT {
		t.Fatal("expected TXT record to be present at delegated target FQDN before CA Accept")
	}
	rem, created, deleted := dnsSrv.stats()
	if rem != 0 || created != 1 || deleted != 1 {
		t.Fatalf("expected delegated TXT cleanup, got rem=%d created=%d deleted=%d", rem, created, deleted)
	}
}

func TestACMEEngine_PropagationTimeoutCancellationAndBadSANCleanup(t *testing.T) {
	// 1. TXT propagation timeout STILL cleans up TXT via defer & increments consecutiveFailures.
	t.Run("PropagationTimeout_StillCleansUpTXT", func(t *testing.T) {
		ca := newMockACMEServer(t)
		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"timeout.test": "cf-zone-to"})

		srv, _, headers := newCertificatesTestServer(t)
		srv.SetACMEHTTPClient(ca.httpClient())
		srv.SetDNSProviderFactory(dnsSrv.providerFactory())
		srv.SetTXTLookup(func(_ context.Context, _ string) ([]string, error) {
			return nil, nil // never propagates
		})

		acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: ca.directoryURL(),
			Email:        "to@timeout.test",
		}, headers)
		var acmeResp protocol.ACMEAccountMutationResponse
		_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

		dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:           "cloudflare",
			Name:               "Timeout CF",
			CloudflareAPIToken: "cf-to-token",
		}, headers)
		var dnsResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                "Timeout Cert",
			ACMEAccountID:       acmeResp.Account.ID,
			Domains:             []string{"app.timeout.test"},
			DefaultDNSAccountID: dnsResp.Account.ID,
		}, headers)
		var certResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

		issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
		if issueRec.Code == http.StatusOK {
			t.Fatalf("expected timeout failure, got 200: %s", issueRec.Body.String())
		}
		rem, created, deleted := dnsSrv.stats()
		if rem != 0 || created != 1 || deleted != 1 {
			t.Fatalf("defer MUST delete temporary TXT on propagation timeout, got rem=%d created=%d deleted=%d", rem, created, deleted)
		}

		// Verify cert recorded failed status + consecutiveFailures=1 + run history entry.
		detailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certResp.Certificate.ID, nil, headers)
		var detail protocol.ManagedCertificateDetailPayload
		_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
		if detail.Certificate.Status != protocol.ManagedCertStatusFailed || detail.Certificate.ConsecutiveFailures != 1 {
			t.Fatalf("expected failed status and consecutiveFailures=1, got %+v", detail.Certificate)
		}
		if len(detail.Runs) != 1 || detail.Runs[0].Status != protocol.CertRunStatusFailed {
			t.Fatalf("expected 1 failed run, got %+v", detail.Runs)
		}
	})

	// 2. Context cancellation STILL cleans up TXT using detached cleanup context.
	t.Run("ContextCancel_StillCleansUpTXT", func(t *testing.T) {
		ca := newMockACMEServer(t)
		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"cancel.test": "cf-zone-cancel"})

		srv, _, headers := newCertificatesTestServer(t)
		srv.SetACMEHTTPClient(ca.httpClient())
		srv.SetDNSProviderFactory(dnsSrv.providerFactory())

		reqCtx, cancelReq := context.WithCancel(context.Background())
		srv.SetTXTLookup(func(_ context.Context, _ string) ([]string, error) {
			cancelReq()
			return nil, context.Canceled
		})

		acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: ca.directoryURL(),
			Email:        "c@cancel.test",
		}, headers)
		var acmeResp protocol.ACMEAccountMutationResponse
		_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

		dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:           "cloudflare",
			Name:               "Cancel CF",
			CloudflareAPIToken: "cf-cancel-token",
		}, headers)
		var dnsResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                "Cancel Cert",
			ACMEAccountID:       acmeResp.Account.ID,
			Domains:             []string{"app.cancel.test"},
			DefaultDNSAccountID: dnsResp.Account.ID,
		}, headers)
		var certResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", strings.NewReader(`{}`)).WithContext(reqCtx)
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("expected cancelled issuance to fail, got 200")
		}
		rem, created, deleted := dnsSrv.stats()
		if rem != 0 || created != 1 || deleted != 1 {
			t.Fatalf("defer MUST delete temporary TXT even on context cancellation, got rem=%d created=%d deleted=%d", rem, created, deleted)
		}
	})

	// 3. Local x509 SAN coverage check rejects certificate missing a requested SAN.
	t.Run("LocalX509Validation_RejectsMissingSAN", func(t *testing.T) {
		ca := newMockACMEServer(t)
		ca.omitLastSAN = true
		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"badsan.test": "cf-zone-san"})

		srv, _, headers := newCertificatesTestServer(t)
		srv.SetACMEHTTPClient(ca.httpClient())
		srv.SetDNSProviderFactory(dnsSrv.providerFactory())
		srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
			return dnsSrv.txtValues(host), nil
		})

		acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: ca.directoryURL(),
			Email:        "san@badsan.test",
		}, headers)
		var acmeResp protocol.ACMEAccountMutationResponse
		_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

		dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
			Provider:           "cloudflare",
			Name:               "SAN CF",
			CloudflareAPIToken: "cf-san-token",
		}, headers)
		var dnsResp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                "Bad SAN Cert",
			ACMEAccountID:       acmeResp.Account.ID,
			Domains:             []string{"a.badsan.test", "b.badsan.test"},
			DefaultDNSAccountID: dnsResp.Account.ID,
		}, headers)
		var certResp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

		issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
		if issueRec.Code == http.StatusOK {
			t.Fatalf("expected local x509 SAN validation failure, got 200: %s", issueRec.Body.String())
		}
		if !strings.Contains(issueRec.Body.String(), "SAN") {
			t.Fatalf("expected SAN error detail, got %s", issueRec.Body.String())
		}
	})
}
