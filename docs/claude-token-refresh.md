# Claude token refresh reliability

Claude access tokens refresh automatically before expiry. The quota-deadline
routing strategy and usage cooldowns are independent of token renewal.

On macOS, native builds wait for a full wake and available network, then allow
30 seconds for connectivity to settle. Maintenance wakes defer refresh. A
bounded two-minute IOKit assertion prevents idle system sleep during the exchange
and credential save. The display is not woken. Build macOS releases with
`CGO_ENABLED=1`; builds without cgo warn that native sleep protection is unavailable.
Linux does not use the power guard.

Refresh deadlines are distributed over the five minutes preceding the existing
four-hour safety margin. After downtime, automatic Claude refresh starts are
spaced at least five seconds apart. Concurrent refreshes for one credential are
serialized, and concurrent unauthorized requests reuse the replacement token.

Claude credentials are written through a private temporary file, synced, renamed,
and followed by a directory sync. A save failure is reported instead of silently
accepting success. The new token pair stays in memory for a save retry after
30 seconds, without another OAuth exchange. Reloading the same old credentials
preserves that pending save; a new login supersedes it. A process crash before a
failed save can be recovered still loses the in-memory pair.

An ambiguous transport failure is not immediately retried with the same rotating
refresh token; the manager backs off before trying again. Explicit temporary
HTTP errors retain bounded retries. A provider `invalid_grant` response on HTTP
400 or 401 stops attempts for that grant and records a sign-in-needed status.
The rejected grant is identified by a SHA-256 fingerprint, never a copied token.
Its still-valid access token remains usable until expiry. A fresh login clears
the condition by replacing the credentials.

These measures reduce avoidable failures. They cannot prevent forced sleep or
power loss, recover an irretrievably lost rotation response, or renew a grant
that the provider has expired or revoked.
