package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/db"
)

const (
	rateLimitWindow = 15 * time.Minute

	// M1: Primary lockout is scoped to (client_ip, account) so an external attacker
	// cannot permanently lock out the sole admin's legitimate IP.
	ipUserMaxFailures   = 5
	ipBurstMaxFailures  = 20
	accountSoftMaxFails = 15

	baseLockDuration       = 15 * time.Minute
	maxIPUserLockDuration  = 60 * time.Minute
	maxAccountSoftCooldown = 5 * time.Minute // Capped soft backoff; never permanent DoS
)

// RateLimiter persists auth failure windows in SQLite (auth_rate_limits) so lockouts survive restarts (S14).
type RateLimiter struct {
	store *db.Store
	clock Clock
}

func NewRateLimiter(store *db.Store, clock Clock) *RateLimiter {
	if clock == nil {
		clock = RealClock{}
	}
	return &RateLimiter{store: store, clock: clock}
}

type bucketPolicy struct {
	key         string
	maxFailures int
	baseLock    time.Duration
	maxLock     time.Duration
}

func bucketsFor(action, clientIP, account string) []bucketPolicy {
	acct := strings.ToLower(strings.TrimSpace(account))
	ip := strings.TrimSpace(clientIP)
	if ip == "" {
		ip = "unknown"
	}
	buckets := []bucketPolicy{
		{
			key:         action + "_ip:" + ip,
			maxFailures: ipBurstMaxFailures,
			baseLock:    baseLockDuration,
			maxLock:     baseLockDuration,
		},
	}
	if acct != "" {
		buckets = append(buckets,
			bucketPolicy{
				key:         action + "_ip_user:" + ip + ":" + acct,
				maxFailures: ipUserMaxFailures,
				baseLock:    baseLockDuration,
				maxLock:     maxIPUserLockDuration,
			},
			bucketPolicy{
				key:         action + "_user:" + acct,
				maxFailures: accountSoftMaxFails,
				baseLock:    1 * time.Minute,
				maxLock:     maxAccountSoftCooldown,
			},
		)
	}
	return buckets
}

// Check reports whether an attempt is allowed; if blocked, returns lockedUntil > now.
func (r *RateLimiter) Check(ctx context.Context, action, clientIP, account string) (allowed bool, lockedUntil time.Time, err error) {
	nowMs := r.clock.Now().UnixMilli()
	var maxLockMs int64

	for _, b := range bucketsFor(action, clientIP, account) {
		var lockedUntilMs int64
		qErr := r.store.Reader().QueryRowContext(ctx,
			`SELECT locked_until_ms FROM auth_rate_limits WHERE scope_key = ?`, b.key,
		).Scan(&lockedUntilMs)
		if errors.Is(qErr, sql.ErrNoRows) {
			continue
		}
		if qErr != nil {
			return false, time.Time{}, qErr
		}
		if lockedUntilMs > nowMs && lockedUntilMs > maxLockMs {
			maxLockMs = lockedUntilMs
		}
	}
	if maxLockMs > nowMs {
		return false, time.UnixMilli(maxLockMs).UTC(), nil
	}
	return true, time.Time{}, nil
}

// RecordFailure increments failure counters and applies exponential backoff lockouts when thresholds are met.
// Returns locked=true if any bucket is now locked.
func (r *RateLimiter) RecordFailure(ctx context.Context, action, clientIP, account string) (locked bool, lockedUntil time.Time, err error) {
	now := r.clock.Now()
	nowMs := now.UnixMilli()
	windowMs := rateLimitWindow.Milliseconds()
	var maxLockMs int64

	err = r.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		for _, b := range bucketsFor(action, clientIP, account) {
			var failedCount int
			var windowStartMs, lockedUntilMs int64
			scanErr := conn.QueryRowContext(ctx,
				`SELECT failed_count, window_start_ms, locked_until_ms FROM auth_rate_limits WHERE scope_key = ?`,
				b.key,
			).Scan(&failedCount, &windowStartMs, &lockedUntilMs)

			if errors.Is(scanErr, sql.ErrNoRows) {
				failedCount = 1
				windowStartMs = nowMs
				lockedUntilMs = 0
			} else if scanErr != nil {
				return scanErr
			} else {
				if nowMs-windowStartMs > windowMs && lockedUntilMs <= nowMs {
					failedCount = 1
					windowStartMs = nowMs
					lockedUntilMs = 0
				} else {
					failedCount++
				}
			}

			if failedCount >= b.maxFailures {
				// Exponential backoff for repeated lockouts: 1x, 2x, 4x capped at b.maxLock.
				over := (failedCount - b.maxFailures) / b.maxFailures
				lockDur := b.baseLock << min(over, 3)
				if lockDur > b.maxLock {
					lockDur = b.maxLock
				}
				candidate := now.Add(lockDur).UnixMilli()
				if candidate > lockedUntilMs {
					lockedUntilMs = candidate
				}
			}

			if lockedUntilMs > maxLockMs {
				maxLockMs = lockedUntilMs
			}

			if _, execErr := conn.ExecContext(ctx, `
				INSERT INTO auth_rate_limits (scope_key, failed_count, window_start_ms, locked_until_ms, updated_at_ms)
				VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(scope_key) DO UPDATE SET
					failed_count = excluded.failed_count,
					window_start_ms = excluded.window_start_ms,
					locked_until_ms = excluded.locked_until_ms,
					updated_at_ms = excluded.updated_at_ms
			`, b.key, failedCount, windowStartMs, lockedUntilMs, nowMs); execErr != nil {
				return execErr
			}
		}
		return nil
	})
	if err != nil {
		return false, time.Time{}, err
	}
	if maxLockMs > nowMs {
		return true, time.UnixMilli(maxLockMs).UTC(), nil
	}
	return false, time.Time{}, nil
}

// Reset clears the (ip, account) and account failure buckets after a successful authentication.
func (r *RateLimiter) Reset(ctx context.Context, action, clientIP, account string) error {
	acct := strings.ToLower(strings.TrimSpace(account))
	ip := strings.TrimSpace(clientIP)
	if acct == "" {
		return nil
	}
	return r.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx,
			`DELETE FROM auth_rate_limits WHERE scope_key IN (?, ?)`,
			action+"_ip_user:"+ip+":"+acct,
			action+"_user:"+acct,
		)
		return err
	})
}
