package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type refreshRecoveryStore struct {
	mu         sync.Mutex
	fail       int
	saved      *Auth
	held       *atomic.Int32
	checkLease bool
}

func (s *refreshRecoveryStore) Save(ctx context.Context, a *Auth) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.checkLease && s.held.Load() != 1 {
		return "", errors.New("power assertion released before save")
	}
	if s.fail > 0 {
		s.fail--
		return "", errors.New("injected disk failure")
	}
	s.saved = a.Clone()
	return a.ID, nil
}
func (s *refreshRecoveryStore) List(context.Context) ([]*Auth, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []*Auth{s.saved.Clone()}, nil
}
func (s *refreshRecoveryStore) Delete(context.Context, string) error { return nil }

type recoveryExecutor struct {
	countingRefreshExecutor
	held           atomic.Int32
	err            error
	cancel         context.CancelFunc
	start, proceed chan struct{}
}

func (e *recoveryExecutor) BeginRefresh(context.Context) (func(), error) {
	e.held.Add(1)
	return func() { e.held.Add(-1) }, nil
}
func (e *recoveryExecutor) Refresh(ctx context.Context, a *Auth) (*Auth, error) {
	e.refreshCalls.Add(1)
	if e.start != nil {
		close(e.start)
		<-e.proceed
	}
	if e.err != nil {
		return nil, e.err
	}
	a.Metadata["access_token"] = "rotated-access"
	a.Metadata["refresh_token"] = "rotated-refresh"
	a.Metadata["expired"] = time.Now().Add(8 * time.Hour).Format(time.RFC3339)
	if e.cancel != nil {
		e.cancel()
	}
	return a, nil
}

func newRefreshRecovery(t *testing.T) (*Manager, *recoveryExecutor, *refreshRecoveryStore, *Auth) {
	t.Helper()
	e := &recoveryExecutor{countingRefreshExecutor: countingRefreshExecutor{id: "claude"}}
	s := &refreshRecoveryStore{held: &e.held}
	m := NewManager(s, nil, nil)
	m.RegisterExecutor(e)
	a, err := m.Register(context.Background(), &Auth{ID: "test-claude", Provider: "claude", Status: StatusActive, Metadata: map[string]any{
		"access_token": "old-access", "refresh_token": "old-refresh", "expired": time.Now().Add(time.Hour).Format(time.RFC3339),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return m, e, s, a
}

func TestClaudeRefreshSaveFailureRetainsRotationWithoutAnotherExchange(t *testing.T) {
	m, e, s, a := newRefreshRecovery(t)
	s.fail = 1
	s.checkLease = true
	if _, err := m.ForceRefreshAuth(context.Background(), a.ID); err == nil {
		t.Fatal("save failure reported as success")
	}
	if e.held.Load() != 0 {
		t.Fatal("power assertion leaked")
	}
	current, _ := m.GetByID(a.ID)
	if !current.Unavailable || current.LastError.Code != "refresh_save_failed" {
		t.Fatalf("bad save failure state: %+v", current)
	}
	if authRefreshToken(s.saved) != "old-refresh" {
		t.Fatal("failed save changed durable state")
	}
	// Retrying the pending disk write must not exchange either old or new grant.
	s.checkLease = false
	got, err := m.ForceRefreshAuth(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unavailable || got.Status != StatusActive || authRefreshToken(got) != "rotated-refresh" {
		t.Fatalf("not recovered: %+v", got)
	}
	if e.refreshCalls.Load() != 1 || authRefreshToken(s.saved) != "rotated-refresh" {
		t.Fatal("rotation lost or repeated")
	}
	// A fresh manager restores the successfully saved pair.
	restarted := NewManager(s, nil, nil)
	if err := restarted.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	loaded, _ := restarted.GetByID(a.ID)
	if authRefreshToken(loaded) != "rotated-refresh" {
		t.Fatal("restart lost saved rotation")
	}
}

func TestClaudeRefreshSaveSurvivesCallerCancellation(t *testing.T) {
	m, e, s, a := newRefreshRecovery(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.cancel = cancel
	s.checkLease = true
	if _, err := m.ForceRefreshAuth(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if authRefreshToken(s.saved) != "rotated-refresh" || e.held.Load() != 0 {
		t.Fatal("canceled caller lost rotation or leaked assertion")
	}
}

func TestClaudePendingSaveCannotOverwriteNewLogin(t *testing.T) {
	m, e, s, a := newRefreshRecovery(t)
	s.fail = 1
	_, _ = m.ForceRefreshAuth(context.Background(), a.ID)
	fresh := a.Clone()
	fresh.Metadata["access_token"] = "login-access"
	fresh.Metadata["refresh_token"] = "login-refresh"
	if _, err := m.Update(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	got, err := m.ForceRefreshAuth(context.Background(), a.ID)
	if err != nil || authRefreshToken(got) != "login-refresh" || e.refreshCalls.Load() != 1 {
		t.Fatal("pending save overwrote a newer login")
	}
}

func TestClaudeConcurrentUnauthorizedRefreshUsesOneRotation(t *testing.T) {
	m, e, _, a := newRefreshRecovery(t)
	e.start = make(chan struct{})
	e.proceed = make(chan struct{})
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { _, err := m.refreshAuthForRequest(context.Background(), a.ID, "old-access"); results <- err }()
	}
	<-e.start
	close(e.proceed)
	for i := 0; i < 8; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if e.refreshCalls.Load() != 1 || e.held.Load() != 0 {
		t.Fatal("concurrent token exchange or leaked assertion")
	}
}

func TestClaudeRejectedGrantStopsRetriesAndSurvivesReload(t *testing.T) {
	m, e, s, a := newRefreshRecovery(t)
	e.err = NewTerminalAuthError(&Error{Message: "invalid_grant", HTTPStatus: 400}, nil)
	if _, err := m.ForceRefreshAuth(context.Background(), a.ID); err == nil {
		t.Fatal("rejected grant accepted")
	}
	current, _ := m.GetByID(a.ID)
	if current.Unavailable || !claudeRefreshRejected(current) {
		t.Fatal("still-valid access should remain usable with relogin warning")
	}
	if _, err := m.ForceRefreshAuth(context.Background(), a.ID); err == nil || e.refreshCalls.Load() != 1 {
		t.Fatal("dead refresh grant retried")
	}
	next, ok := nextRefreshCheckAt(time.Now(), current, time.Minute)
	exp, _ := current.AccessTokenExpirationTime()
	if !ok || !next.Equal(exp) {
		t.Fatal("must retire rejected grant at access expiry")
	}
	m.markClaudeRefreshRejected(a.ID, current, exp.Add(time.Second))
	current, _ = m.GetByID(a.ID)
	if !current.Unavailable || current.Status != StatusError {
		t.Fatal("expired access stayed active")
	}
	if _, ok := nextRefreshCheckAt(exp.Add(time.Second), current, time.Minute); ok {
		t.Fatal("terminal refresh still scheduled")
	}
	reloaded := NewManager(s, nil, nil)
	if err := reloaded.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	loaded, _ := reloaded.GetByID(a.ID)
	if !claudeRefreshRejected(loaded) {
		t.Fatal("reload forgot rejected grant")
	}
	fresh := a.Clone()
	fresh.Metadata["refresh_token"] = "new-login"
	fresh.LastError = nil
	fresh.Status = StatusActive
	fresh.Unavailable = false
	if _, err := m.Update(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	current, _ = m.GetByID(a.ID)
	if claudeRefreshRejected(current) {
		t.Fatal("new login still rejected")
	}
}

func TestClaudeTemporaryFailureDoesNotRequireLogin(t *testing.T) {
	m, e, _, a := newRefreshRecovery(t)
	e.err = errors.New("connection reset")
	_, _ = m.ForceRefreshAuth(context.Background(), a.ID)
	current, _ := m.GetByID(a.ID)
	if claudeRefreshRejected(current) || !current.NextRefreshAfter.After(time.Now()) {
		t.Fatal("temporary failure made permanent")
	}
}

func TestClaudeRefreshDeadlinesAndOverdueDispatchAreStaggered(t *testing.T) {
	setRefreshLeadFactory(t, "claude", func() *time.Duration { d := 4 * time.Hour; return &d })
	now := time.Now()
	seen := map[time.Time]bool{}
	for i := 0; i < 7; i++ {
		a := &Auth{ID: fmt.Sprint(i), Provider: "claude", Metadata: map[string]any{"refresh_token": "r"}}
		due := refreshDueAt(a, now)
		if due.After(now) || due.Before(now.Add(-5*time.Minute)) {
			t.Fatal("jitter escaped safety margin")
		}
		seen[due] = true
	}
	if len(seen) < 5 {
		t.Fatal("refresh deadlines remain clustered")
	}
	m, e, _, a := newRefreshRecovery(t)
	for i := 0; i < 3; i++ {
		c := a.Clone()
		c.ID = fmt.Sprint(i)
		c.Metadata["expired"] = now.Add(-time.Hour).Format(time.RFC3339)
		if _, err := m.Register(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	loop := newAuthAutoRefreshLoop(m, time.Minute, 3)
	for i := 0; i < 3; i++ {
		loop.handleDueAuth(context.Background(), now, fmt.Sprint(i))
	}
	if len(loop.jobs) != 1 || e.refreshCalls.Load() != 0 {
		t.Fatal("overdue credentials dispatched together")
	}
	loop.handleDue(context.Background(), now.Add(claudeRefreshSpacing))
	if len(loop.jobs) != 2 {
		t.Fatal("next staggered credential not dispatched")
	}
}

func TestClaudePendingSaveSurvivesReloadOfOldCredentials(t *testing.T) {
	m, e, s, a := newRefreshRecovery(t)
	s.fail = 1
	if _, err := m.ForceRefreshAuth(context.Background(), a.ID); err == nil {
		t.Fatal("expected save failure")
	}
	if err := m.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := m.ForceRefreshAuth(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if authRefreshToken(got) != "rotated-refresh" || authRefreshToken(s.saved) != "rotated-refresh" || e.refreshCalls.Load() != 1 {
		t.Fatal("reload lost unsaved rotation")
	}
}

func TestClaudeRejectionRestoredFromCredentialMetadata(t *testing.T) {
	m, _, _, a := newRefreshRecovery(t)
	a.Metadata[claudeRefreshRejectedKey] = refreshFingerprint(a)
	// Disk stores credential metadata, not runtime errors or availability.
	a.LastError = nil
	a.StatusMessage = ""
	got, err := m.Update(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastError == nil || got.LastError.Code != "reauthentication_required" || got.Unavailable {
		t.Fatal("reload lost warning or blocked valid access")
	}
	if blocked, _, _ := isAuthBlockedForModel(got, "claude-test", time.Now()); blocked {
		t.Fatal("rejected refresh grant blocked unexpired access token")
	}
	got.Metadata["expired"] = time.Now().Add(-time.Hour).Format(time.RFC3339)
	got.LastError = nil
	got.Unavailable = false
	got, err = m.Update(context.Background(), got)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Unavailable || got.Status != StatusError || got.LastError == nil {
		t.Fatal("expired rejected credential remained usable")
	}
}
