package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

const claudeRefreshRejectedKey = "claude_refresh_rejected"
const refreshSaveBackoff = 30 * time.Second
const claudeRefreshSpacing = 5 * time.Second

func isClaudeOAuth(a *Auth) bool {
	return a != nil && strings.EqualFold(a.Provider, "claude") && authRefreshToken(a) != ""
}

func refreshFingerprint(a *Auth) string {
	sum := sha256.Sum256([]byte(authRefreshToken(a)))
	return hex.EncodeToString(sum[:])
}

func claudeRefreshRejected(a *Auth) bool {
	return isClaudeOAuth(a) && authMetadataString(a, claudeRefreshRejectedKey) == refreshFingerprint(a)
}

// Keep the four-hour safety margin while avoiding identical refresh deadlines.
func refreshDueAt(a *Auth, due time.Time) time.Time {
	if !isClaudeOAuth(a) {
		return due
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(a.ID))
	return due.Add(-time.Duration(h.Sum32()%300) * time.Second)
}

func reauthenticationError() *Error {
	return &Error{Code: "reauthentication_required", Message: "Claude refresh token was rejected; sign in again", HTTPStatus: 401}
}

func restoreClaudeRefreshRejection(a *Auth, now time.Time) {
	if !claudeRefreshRejected(a) || a.Disabled || a.Status == StatusDisabled {
		return
	}
	a.LastError = reauthenticationError()
	a.StatusMessage = a.LastError.Message
	a.NextRefreshAfter = time.Time{}
	if !a.HasValidAccessToken(now) {
		a.Status, a.Unavailable = StatusError, true
	}
}

// Record the rejected token's fingerprint, not the token. Binding the marker to
// that exact grant lets a fresh login recover even across restarts/watch reloads.
func (m *Manager) markClaudeRefreshRejected(id string, base *Auth, now time.Time) {
	m.mu.Lock()
	current := m.auths[id]
	if current == nil || current.RegistrationEpoch != base.RegistrationEpoch || CredentialsChanged(base, current) {
		m.mu.Unlock()
		return
	}
	current = current.Clone()
	if current.Metadata == nil {
		current.Metadata = make(map[string]any)
	}
	current.Metadata[claudeRefreshRejectedKey] = refreshFingerprint(current)
	current.Generation++
	current.UpdatedAt = now
	restoreClaudeRefreshRejection(current, now)
	m.auths[id] = current
	m.mu.Unlock()
	if m.scheduler != nil {
		m.scheduler.upsertAuth(current.Clone())
	}
	if err := m.persist(context.Background(), current.Clone()); err != nil {
		log.Warnf("cannot save reauthentication state for %s: %s", id, safeErrorDiagnosticForLog(err))
	}
	m.queueRefreshReschedule(id)
}

func (m *Manager) markRefreshSavePending(base *Auth, now time.Time, err error) {
	m.mu.Lock()
	current := m.auths[base.ID]
	if current == nil || current.RegistrationEpoch != base.RegistrationEpoch || CredentialsChanged(base, current) {
		m.mu.Unlock()
		return
	}
	current = current.Clone()
	current.Generation++
	current.UpdatedAt = now
	current.Status, current.Unavailable = StatusError, true
	current.NextRefreshAfter = now.Add(refreshSaveBackoff)
	current.LastError = &Error{Code: "refresh_save_failed", Message: "New credentials are retained in memory; retrying their save", Retryable: true, HTTPStatus: 503}
	current.StatusMessage = current.LastError.Message
	m.auths[base.ID] = current
	m.mu.Unlock()
	if m.scheduler != nil {
		m.scheduler.upsertAuth(current.Clone())
	}
	m.queueRefreshReschedule(base.ID)
	log.Warnf("credential refresh save failed for %s (%s); retaining rotated tokens for save retry: %s", base.Provider, base.ID, safeErrorDiagnosticForLog(err))
}
