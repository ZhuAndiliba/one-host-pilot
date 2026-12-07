package ohpd

import (
	"context"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	// CertRenewerActor is the audit and execution-run actor attributed to all
	// unattended background renewals and disconnect-recovery catchup deploys.
	CertRenewerActor = "system:cert-renewer"

	certSweepRunTimeout   = 10 * time.Minute
	certCatchupRunTimeout = 5 * time.Minute
)

// CertificateSweepResult summarizes a single deterministic certificate
// auto-renewal and catchup deployment sweep pass.
type CertificateSweepResult struct {
	SkippedPluginDisabled bool
	RenewedCount          int
	RenewalFailedCount    int
	DeployedTargetCount   int
	BlockedTargetCount    int
	FailedTargetCount     int
	CatchupTargetCount    int
}

// StartCertificateSweeper launches the periodic background managed-certificate
// auto-renewal and stale-target catchup sweeper until ctx is canceled.
// It also enables non-blocking tracked background execution for probe-recovery
// catchup deployments tied to the server lifecycle context.
func (s *Server) StartCertificateSweeper(ctx context.Context) {
	interval := s.cfg.CertSweepInterval
	if interval <= 0 {
		interval = DefaultCertSweepInterval
	}

	s.certCatchupMu.Lock()
	s.certBgCtx = ctx
	s.certCatchupAsync = true
	s.certCatchupMu.Unlock()

	ticker := time.NewTicker(interval)
	go func() {
		defer func() {
			ticker.Stop()
			s.certCatchupMu.Lock()
			s.certCatchupAsync = false
			s.certBgCtx = nil
			s.certCatchupMu.Unlock()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweepCtx, cancel := context.WithTimeout(ctx, certSweepRunTimeout)
				res, err := s.RunCertificateSweepNow(sweepCtx)
				cancel()
				if err != nil {
					if ctx.Err() == nil {
						s.logger.Printf("ohpd certificate sweeper error: %v", err)
					}
					continue
				}
				if res.RenewedCount > 0 || res.RenewalFailedCount > 0 || res.CatchupTargetCount > 0 {
					s.logger.Printf(
						"ohpd certificate sweeper completed (renewed=%d renewal_failed=%d deployed=%d blocked=%d failed=%d catchup=%d)",
						res.RenewedCount,
						res.RenewalFailedCount,
						res.DeployedTargetCount,
						res.BlockedTargetCount,
						res.FailedTargetCount,
						res.CatchupTargetCount,
					)
				}
			}
		}
	}()
}

// WaitCertificateCatchups blocks until all in-flight background probe-recovery
// certificate catchup goroutines have completed.
func (s *Server) WaitCertificateCatchups() {
	s.certCatchupWG.Wait()
}

func (s *Server) tryAcquireHostCatchup(hostID string) (release func(), ok bool) {
	s.certCatchupMu.Lock()
	defer s.certCatchupMu.Unlock()
	if s.certCatchupInFlight == nil {
		s.certCatchupInFlight = make(map[string]struct{})
	}
	if _, busy := s.certCatchupInFlight[hostID]; busy {
		return nil, false
	}
	s.certCatchupInFlight[hostID] = struct{}{}
	return func() {
		s.certCatchupMu.Lock()
		delete(s.certCatchupInFlight, hostID)
		s.certCatchupMu.Unlock()
	}, true
}

func managedCertHasIssuedPEM(rec *ManagedCertificateRecord) bool {
	if rec == nil {
		return false
	}
	return strings.TrimSpace(rec.FullchainPEMEnc) != "" && strings.TrimSpace(rec.PrivkeyPEMEnc) != ""
}

func managedCertNeedsAutoRenewal(rec *ManagedCertificateRecord, now time.Time) (action string, auditAction string, eligible bool) {
	if rec == nil || !rec.AutoRenew {
		return "", "", false
	}
	// Honor exponential backoff window after failures.
	if rec.NextRetryAt != nil && now.Before(rec.NextRetryAt.UTC()) {
		return "", "", false
	}

	renewBefore := rec.RenewBeforeDays
	if renewBefore <= 0 {
		renewBefore = defaultCertRenewBeforeDays
	}

	if managedCertHasIssuedPEM(rec) && rec.CertNotAfter != nil {
		daysLeft := computeCertDaysLeft(rec.CertNotAfter, now)
		if daysLeft != nil && *daysLeft <= renewBefore {
			return protocol.CertRunActionRenew, "certificate_renew", true
		}
		return "", "", false
	}

	// Auto-managed unissued certificates: pick up brand-new pending certs as well
	// as previously failed unissued certs once their exponential backoff expires.
	switch strings.TrimSpace(rec.Status) {
	case "", protocol.ManagedCertStatusPending:
		return protocol.CertRunActionIssue, "certificate_issue", true
	case protocol.ManagedCertStatusFailed:
		if rec.ConsecutiveFailures > 0 {
			return protocol.CertRunActionIssue, "certificate_issue", true
		}
	}
	return "", "", false
}

// targetNeedsCatchup reports whether an enabled deployment target on an online
// host is explicitly marked pending catchup (blocked_disconnected or
// pending_retry) and does not already hold the current issued certificate
// fingerprint. Targets in synced or idle state are NOT auto-deployed by
// catchup so manual reissuance never bypasses explicit Deploy confirmation.
func targetNeedsCatchup(t CertificateDeployTargetRecord, cert *ManagedCertificateRecord) bool {
	if !t.Enabled || !managedCertHasIssuedPEM(cert) {
		return false
	}
	certFP := strings.TrimSpace(cert.CertFingerprint)
	if certFP == "" {
		return false
	}
	if strings.TrimSpace(t.LastDeployedFingerprint) == certFP {
		return false
	}
	switch strings.TrimSpace(t.Status) {
	case protocol.CertDeployTargetStatusBlockedDisconnected, protocol.CertDeployTargetStatusPendingRetry:
		return true
	default:
		return false
	}
}

// RunCertificateSweepNow executes one deterministic pass of:
//  1. Plugin enabled guard (immediately returns when certificates plugin is disabled).
//  2. Auto-issuance / auto-renewal for auto_renew=true certificates that are
//     either unissued (pending / failed past backoff) or inside their
//     renew_before_days window and outside any exponential backoff window,
//     followed by sequential deployment to all enabled targets (actor = system:cert-renewer).
//  3. Catchup deployment for online hosts whose enabled targets are explicitly
//     pending catchup (blocked_disconnected or pending_retry) with a fingerprint
//     behind the current issued certificate.
func (s *Server) RunCertificateSweepNow(ctx context.Context) (CertificateSweepResult, error) {
	var result CertificateSweepResult

	enabled, err := s.store.IsPluginEnabled(ctx, certificatesPluginID)
	if err != nil {
		return result, err
	}
	if !enabled {
		result.SkippedPluginDisabled = true
		return result, nil
	}

	// Refresh host disconnect freshness before evaluating renewals and catchups.
	_, _ = s.SweepNow(ctx)

	certs, err := s.store.ListManagedCertificates(ctx)
	if err != nil {
		return result, err
	}

	certByID := make(map[string]*ManagedCertificateRecord, len(certs))
	deployedThisSweep := make(map[string]bool)

	for i := range certs {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		// Re-check plugin toggle between certificates in case an admin disabled it mid-sweep.
		stillEnabled, pErr := s.store.IsPluginEnabled(ctx, certificatesPluginID)
		if pErr != nil {
			return result, pErr
		}
		if !stillEnabled {
			result.SkippedPluginDisabled = true
			return result, nil
		}

		cert := &certs[i]
		certByID[cert.ID] = cert

		now := s.now().UTC()
		if _, _, eligible := managedCertNeedsAutoRenewal(cert, now); !eligible {
			continue
		}

		release, locked := s.tryAcquireCertLock(cert.ID)
		if !locked {
			continue
		}

		func() {
			defer release()

			// Re-verify inside per-certificate mutex to prevent TOCTOU races.
			latest, gErr := s.store.GetManagedCertificate(ctx, cert.ID)
			if gErr != nil || latest == nil {
				return
			}
			action, auditAction, ok := managedCertNeedsAutoRenewal(latest, s.now().UTC())
			if !ok {
				return
			}

			updatedCert, _, _, _, issueErr := s.issueManagedCertificate(
				ctx,
				latest,
				action,
				CertRenewerActor,
				CertRenewerActor,
				false,
				auditAction,
			)
			if issueErr != nil {
				result.RenewalFailedCount++
				return
			}

			result.RenewedCount++
			deployedThisSweep[updatedCert.ID] = true
			certByID[updatedCert.ID] = updatedCert

			deployResp, _, _ := s.DeployCertificateTargets(ctx, updatedCert.ID, nil, CertDeployOptions{
				Action:          protocol.CertRunActionDeploy,
				TriggerSource:   CertRenewerActor,
				Actor:           CertRenewerActor,
				ViaConfirmation: false,
				SkipLock:        true,
			})
			result.DeployedTargetCount += deployResp.SucceededCount
			result.BlockedTargetCount += deployResp.BlockedCount
			result.FailedTargetCount += deployResp.FailedCount
		}()
	}

	// Step 3: Sweep-driven catchup for online hosts whose enabled targets are
	// explicitly pending catchup (blocked_disconnected or pending_retry) with a
	// stale fingerprint.
	allTargets, err := s.store.ListAllCertificateDeployTargets(ctx)
	if err != nil {
		return result, err
	}
	if len(allTargets) == 0 {
		return result, nil
	}

	hostMap := s.loadHostNodeMap(ctx, s.now().UTC())
	var certOrder []string
	targetsByCert := make(map[string][]string)

	for _, t := range allTargets {
		if deployedThisSweep[t.ManagedCertificateID] {
			continue
		}
		cert := certByID[t.ManagedCertificateID]
		if !targetNeedsCatchup(t, cert) {
			continue
		}
		host, ok := hostMap[t.HostID]
		if !ok || host.ProbeStatus == protocol.ProbeStatusDisconnected {
			continue
		}
		if _, seen := targetsByCert[t.ManagedCertificateID]; !seen {
			certOrder = append(certOrder, t.ManagedCertificateID)
		}
		targetsByCert[t.ManagedCertificateID] = append(targetsByCert[t.ManagedCertificateID], t.ID)
	}

	for _, certID := range certOrder {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		stillEnabled, pErr := s.store.IsPluginEnabled(ctx, certificatesPluginID)
		if pErr != nil {
			return result, pErr
		}
		if !stillEnabled {
			result.SkippedPluginDisabled = true
			return result, nil
		}
		succeeded, blocked, failed := s.catchupCertificateTargetsForCert(ctx, certID, targetsByCert[certID])
		result.CatchupTargetCount += succeeded
		result.BlockedTargetCount += blocked
		result.FailedTargetCount += failed
	}

	return result, nil
}

// catchupCertificateTargetsForCert acquires the per-certificate mutex, re-checks
// plugin state, target catchup eligibility, and host online status to avoid
// TOCTOU duplicates, then executes catchup_deploy for qualifying targets.
func (s *Server) catchupCertificateTargetsForCert(
	ctx context.Context,
	certID string,
	candidateTargetIDs []string,
) (succeeded, blocked, failed int) {
	if len(candidateTargetIDs) == 0 {
		return 0, 0, 0
	}
	enabled, err := s.store.IsPluginEnabled(ctx, certificatesPluginID)
	if err != nil || !enabled {
		return 0, 0, 0
	}

	release, locked := s.tryAcquireCertLock(certID)
	if !locked {
		return 0, 0, 0
	}
	defer release()

	enabled, err = s.store.IsPluginEnabled(ctx, certificatesPluginID)
	if err != nil || !enabled {
		return 0, 0, 0
	}
	cert, err := s.store.GetManagedCertificate(ctx, certID)
	if err != nil || !managedCertHasIssuedPEM(cert) || strings.TrimSpace(cert.CertFingerprint) == "" {
		return 0, 0, 0
	}

	_, _ = s.SweepNow(ctx)
	now := s.now().UTC()

	eligibleIDs := make([]string, 0, len(candidateTargetIDs))
	for _, tid := range candidateTargetIDs {
		t, gErr := s.store.GetCertificateDeployTarget(ctx, certID, tid)
		if gErr != nil || t == nil || !targetNeedsCatchup(*t, cert) {
			continue
		}
		host, hErr := s.store.GetHost(ctx, t.HostID, now)
		if hErr != nil || host == nil || host.ProbeStatus == protocol.ProbeStatusDisconnected {
			continue
		}
		eligibleIDs = append(eligibleIDs, t.ID)
	}
	if len(eligibleIDs) == 0 {
		return 0, 0, 0
	}

	resp, _, _ := s.DeployCertificateTargets(ctx, certID, eligibleIDs, CertDeployOptions{
		Action:          protocol.CertRunActionCatchupDeploy,
		TriggerSource:   CertRenewerActor,
		Actor:           CertRenewerActor,
		ViaConfirmation: false,
		SkipLock:        true,
	})
	return resp.SucceededCount, resp.BlockedCount, resp.FailedCount
}

// dispatchHostCertificateCatchup checks whether a host recovering from
// disconnected to online has enabled certificate deploy targets pending catchup
// (blocked_disconnected or pending_retry with a stale fingerprint) and runs
// automated catchup_deploy when the certificates plugin is enabled.
func (s *Server) dispatchHostCertificateCatchup(reqCtx context.Context, hostID string) {
	enabled, err := s.store.IsPluginEnabled(reqCtx, certificatesPluginID)
	if err != nil || !enabled {
		return
	}

	targets, err := s.store.ListCertificateDeployTargetsByHost(reqCtx, hostID)
	if err != nil || len(targets) == 0 {
		return
	}

	var certOrder []string
	targetsByCert := make(map[string][]string)
	certCache := make(map[string]*ManagedCertificateRecord)

	for _, t := range targets {
		if !t.Enabled {
			continue
		}
		cert, cached := certCache[t.ManagedCertificateID]
		if !cached {
			loaded, gErr := s.store.GetManagedCertificate(reqCtx, t.ManagedCertificateID)
			if gErr == nil {
				cert = loaded
			}
			certCache[t.ManagedCertificateID] = cert
		}
		if !targetNeedsCatchup(t, cert) {
			continue
		}
		if _, seen := targetsByCert[t.ManagedCertificateID]; !seen {
			certOrder = append(certOrder, t.ManagedCertificateID)
		}
		targetsByCert[t.ManagedCertificateID] = append(targetsByCert[t.ManagedCertificateID], t.ID)
	}
	if len(certOrder) == 0 {
		return
	}

	releaseHost, acquired := s.tryAcquireHostCatchup(hostID)
	if !acquired {
		return
	}

	runCatchup := func(runCtx context.Context) {
		defer releaseHost()
		for _, certID := range certOrder {
			if runCtx.Err() != nil {
				return
			}
			_, _, _ = s.catchupCertificateTargetsForCert(runCtx, certID, targetsByCert[certID])
		}
	}

	s.certCatchupMu.Lock()
	asyncMode := s.certCatchupAsync
	bgCtx := s.certBgCtx
	if asyncMode {
		s.certCatchupWG.Add(1)
	}
	s.certCatchupMu.Unlock()

	if asyncMode {
		parent := bgCtx
		if parent == nil {
			parent = context.Background()
		}
		go func() {
			defer s.certCatchupWG.Done()
			catchupCtx, cancel := context.WithTimeout(parent, certCatchupRunTimeout)
			defer cancel()
			runCatchup(catchupCtx)
		}()
		return
	}

	catchupCtx, cancel := context.WithTimeout(reqCtx, certCatchupRunTimeout)
	defer cancel()
	runCatchup(catchupCtx)
}
