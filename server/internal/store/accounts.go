package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"recapito/server/internal/secret"
)

// Admin is the single administrator account.
type Admin struct {
	ID           int64
	Username     string
	PasswordHash string
}

// HasAdmin reports whether any admin account exists.
func (s *Store) HasAdmin(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admins").Scan(&n)
	return n > 0, err
}

// SetAdmin creates the admin or replaces the password of the existing one,
// and ends every session so a changed password locks out old logins.
func (s *Store) SetAdmin(ctx context.Context, username, passwordHash string) error {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// There is exactly one admin account. Refusing a second name here keeps a
	// typo in the username from silently creating another administrator.
	var existing sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT MIN(username) FROM admins").Scan(&existing); err != nil {
		return err
	}
	if existing.Valid && existing.String != username {
		return fmt.Errorf("%w: the admin account is %q; use that username to change its password", ErrConflict, existing.String)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO admins(username, password_hash, created_at) VALUES (?,?,?)
		ON CONFLICT(username) DO UPDATE SET password_hash = excluded.password_hash`, username, passwordHash, s.nowMS()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions"); err != nil {
		return err
	}
	return tx.Commit()
}

// AdminByUsername returns the admin with username.
func (s *Store) AdminByUsername(ctx context.Context, username string) (Admin, error) {
	var a Admin
	err := s.db.QueryRowContext(ctx, "SELECT id, username, password_hash FROM admins WHERE username = ?", username).
		Scan(&a.ID, &a.Username, &a.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return Admin{}, ErrNotFound
	}
	return a, err
}

// Session is an authenticated admin browser session.
type Session struct {
	AdminID   int64
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

// CreateSession starts a session and returns its plaintext cookie token. It
// succeeds only while the admin's stored password hash is still verifiedHash,
// so a login that was checked before a password change cannot start a session after it.
func (s *Store) CreateSession(ctx context.Context, adminID int64, verifiedHash string, ttl time.Duration) (token string, sess Session, err error) {
	token, err = secret.NewToken(secret.PrefixSession)
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := secret.NewToken("")
	if err != nil {
		return "", Session{}, err
	}
	now := s.now()
	exp := now.Add(ttl)
	res, err := s.db.ExecContext(ctx, `INSERT INTO admin_sessions(token_hash, admin_id, csrf_token, created_at, expires_at)
		SELECT ?, id, ?, ?, ? FROM admins WHERE id = ? AND password_hash = ?`,
		secret.HashToken(token), csrf, s.ms(now), s.ms(exp), adminID, verifiedHash)
	if err != nil {
		return "", Session{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", Session{}, ErrNotFound
	}
	sess = Session{AdminID: adminID, CSRFToken: csrf, ExpiresAt: exp}
	return token, sess, nil
}

// SessionByToken returns the live session for a cookie token.
func (s *Store) SessionByToken(ctx context.Context, token string) (Session, error) {
	var sess Session
	var exp int64
	err := s.db.QueryRowContext(ctx, `SELECT s.admin_id, a.username, s.csrf_token, s.expires_at
		FROM admin_sessions s JOIN admins a ON a.id = s.admin_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, secret.HashToken(token), s.nowMS()).
		Scan(&sess.AdminID, &sess.Username, &sess.CSRFToken, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	sess.ExpiresAt = s.at(exp)
	return sess, err
}

// DeleteSession ends the session for a cookie token.
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE token_hash = ?", secret.HashToken(token))
	return err
}

// Integration is one source configured by the admin.
type Integration struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Protocol       string     `json:"protocol"`
	Topic          string     `json:"topic,omitempty"`
	Enabled        bool       `json:"enabled"`
	CredentialHint string     `json:"credential_hint"`
	CreatedAt      time.Time  `json:"created_at"`
	RotatedAt      *time.Time `json:"rotated_at,omitempty"`
	LastReceivedAt *time.Time `json:"last_received_at,omitempty"`
	Mapping        *Mapping   `json:"mapping,omitempty"`
}

const integrationCols = "id, name, protocol, topic, enabled, credential_hint, created_at, rotated_at, last_received_at, mapping"

func scanIntegration(row interface{ Scan(...any) error }) (Integration, error) {
	var i Integration
	var created int64
	var rot, last sql.NullInt64
	var enabled int
	var mapping string
	if err := row.Scan(&i.ID, &i.Name, &i.Protocol, &i.Topic, &enabled, &i.CredentialHint, &created, &rot, &last, &mapping); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Integration{}, ErrNotFound
		}
		return Integration{}, err
	}
	i.Enabled = enabled == 1
	if mapping != "" {
		if err := json.Unmarshal([]byte(mapping), &i.Mapping); err != nil {
			return Integration{}, fmt.Errorf("integration %s: mapping: %w", i.ID, err)
		}
	}
	i.CreatedAt = time.UnixMilli(created).UTC()
	i.RotatedAt = nullTime(rot)
	i.LastReceivedAt = nullTime(last)
	return i, nil
}

// reservedTopics are first path segments the server serves itself; an ntfy
// topic with one of these names would collide on a single host.
var reservedTopics = map[string]bool{"api": true, "hooks": true, "healthz": true, "assets": true, "message": true}

// ValidNtfyTopic reports whether topic is usable as an ntfy topic: 1-64 of
// letters, digits, "_" or "-", and not a reserved path segment.
func ValidNtfyTopic(topic string) bool {
	if topic == "" || len(topic) > 64 || reservedTopics[strings.ToLower(topic)] {
		return false
	}
	for _, c := range topic {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// CreateIntegration adds an integration and returns it with its plaintext
// credential, which is not stored and cannot be read again.
func (s *Store) CreateIntegration(ctx context.Context, name, protocol, topic string) (Integration, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 || len(topic) > 200 {
		return Integration{}, "", ErrInvalid
	}
	switch protocol {
	case "ntfy":
		if !ValidNtfyTopic(topic) {
			return Integration{}, "", ErrInvalid
		}
	case "gotify", "discord", "slack", "webhook", "apprise", "telegram":
	default:
		return Integration{}, "", ErrInvalid
	}
	id, err := secret.NewID("int_")
	if err != nil {
		return Integration{}, "", err
	}
	cred, err := secret.NewToken(secret.PrefixSource)
	if err != nil {
		return Integration{}, "", err
	}
	// Insert and read back in one transaction so the caller's one-time credential
	// is returned with a result that is already committed, with no later read to fail.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Integration{}, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO integrations(id, name, protocol, topic, enabled, credential_hash, credential_hint, created_at)
		VALUES (?,?,?,?,1,?,?,?)`, id, name, protocol, topic, secret.HashToken(cred), secret.Hint(cred, secret.PrefixSource), s.nowMS()); err != nil {
		return Integration{}, "", err
	}
	i, err := scanIntegration(tx.QueryRowContext(ctx, "SELECT "+integrationCols+" FROM integrations WHERE id = ?", id))
	if err != nil {
		return Integration{}, "", err
	}
	return i, cred, tx.Commit()
}

// Integration returns one integration.
func (s *Store) Integration(ctx context.Context, id string) (Integration, error) {
	return scanIntegration(s.db.QueryRowContext(ctx, "SELECT "+integrationCols+" FROM integrations WHERE id = ?", id))
}

// Integrations lists all integrations, oldest first.
func (s *Store) Integrations(ctx context.Context) ([]Integration, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+integrationCols+" FROM integrations ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Integration{}
	for rows.Next() {
		i, err := scanIntegration(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// IntegrationByCredential returns the integration a source credential belongs to.
func (s *Store) IntegrationByCredential(ctx context.Context, token string) (Integration, error) {
	return scanIntegration(s.db.QueryRowContext(ctx, "SELECT "+integrationCols+" FROM integrations WHERE credential_hash = ?", secret.HashToken(token)))
}

// UpdateIntegration changes the name and/or enabled flag.
func (s *Store) UpdateIntegration(ctx context.Context, id string, name *string, enabled *bool) (Integration, error) {
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" || len(n) > 100 {
			return Integration{}, ErrInvalid
		}
		name = &n
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Integration{}, err
	}
	defer tx.Rollback()
	if name != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE integrations SET name = ? WHERE id = ?", *name, id); err != nil {
			return Integration{}, err
		}
	}
	if enabled != nil {
		v := 0
		if *enabled {
			v = 1
		}
		if _, err := tx.ExecContext(ctx, "UPDATE integrations SET enabled = ? WHERE id = ?", v, id); err != nil {
			return Integration{}, err
		}
	}
	i, err := scanIntegration(tx.QueryRowContext(ctx, "SELECT "+integrationCols+" FROM integrations WHERE id = ?", id))
	if err != nil {
		return Integration{}, err
	}
	return i, tx.Commit()
}

// RotateIntegration replaces the credential; the old one stops working at once.
func (s *Store) RotateIntegration(ctx context.Context, id string) (Integration, string, error) {
	cred, err := secret.NewToken(secret.PrefixSource)
	if err != nil {
		return Integration{}, "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Integration{}, "", err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE integrations SET credential_hash = ?, credential_hint = ?, rotated_at = ? WHERE id = ?",
		secret.HashToken(cred), secret.Hint(cred, secret.PrefixSource), s.nowMS(), id)
	if err != nil {
		return Integration{}, "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Integration{}, "", ErrNotFound
	}
	i, err := scanIntegration(tx.QueryRowContext(ctx, "SELECT "+integrationCols+" FROM integrations WHERE id = ?", id))
	if err != nil {
		return Integration{}, "", err
	}
	return i, cred, tx.Commit()
}

// DeleteIntegration removes an integration with its stored messages, so that a
// phone that was away cannot fetch them and bring the integration back.
func (s *Store) DeleteIntegration(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "DELETE FROM integrations WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE integration_id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// Device is a paired phone.
type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Platform   string     `json:"platform"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	RevokedAt  *time.Time `json:"-"`
	// CanCreateIntegrations lets the phone create and delete integrations, the one thing beyond reading it may do, and only when the admin allows it.
	CanCreateIntegrations bool `json:"can_create_integrations"`
}

const deviceCols = "id, name, platform, created_at, last_seen_at, revoked_at, can_create_integrations"

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var created, seen int64
	var rev sql.NullInt64
	if err := row.Scan(&d.ID, &d.Name, &d.Platform, &created, &seen, &rev, &d.CanCreateIntegrations); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Device{}, ErrNotFound
		}
		return Device{}, err
	}
	d.CreatedAt = time.UnixMilli(created).UTC()
	d.LastSeenAt = time.UnixMilli(seen).UTC()
	d.RevokedAt = nullTime(rev)
	return d, nil
}

// CreatePairingToken issues a single-use token an admin hands to a phone.
func (s *Store) CreatePairingToken(ctx context.Context, ttl time.Duration) (string, time.Time, error) {
	tok, err := secret.NewToken(secret.PrefixPairing)
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	exp := now.Add(ttl)
	if _, err := s.db.ExecContext(ctx, "INSERT INTO pairing_tokens(token_hash, created_at, expires_at) VALUES (?,?,?)",
		secret.HashToken(tok), s.ms(now), s.ms(exp)); err != nil {
		return "", time.Time{}, err
	}
	return tok, exp, nil
}

// PairDevice spends a pairing token and creates a device with its own credential.
// Spending and creating share one transaction, so a failed pairing leaves the token usable.
func (s *Store) PairDevice(ctx context.Context, pairingToken, name, platform string) (dev Device, credential string, latestCursor int64, err error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 || len(platform) > 40 {
		return Device{}, "", 0, ErrInvalid
	}
	id, err := secret.NewID("dev_")
	if err != nil {
		return Device{}, "", 0, err
	}
	cred, err := secret.NewToken(secret.PrefixDevice)
	if err != nil {
		return Device{}, "", 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Device{}, "", 0, err
	}
	defer tx.Rollback()
	now := s.nowMS()
	res, err := tx.ExecContext(ctx, "UPDATE pairing_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?",
		now, secret.HashToken(pairingToken), now)
	if err != nil {
		return Device{}, "", 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Device{}, "", 0, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO devices(id, name, platform, credential_hash, created_at, last_seen_at) VALUES (?,?,?,?,?,?)",
		id, name, platform, secret.HashToken(cred), now, now); err != nil {
		return Device{}, "", 0, err
	}
	d, err := scanDevice(tx.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM devices WHERE id = ?", id))
	if err != nil {
		return Device{}, "", 0, err
	}
	var latest int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'messages'), 0)").Scan(&latest); err != nil {
		return Device{}, "", 0, err
	}
	return d, cred, latest, tx.Commit()
}

// DeviceByCredential returns the active device for a device credential.
func (s *Store) DeviceByCredential(ctx context.Context, token string) (Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM devices WHERE credential_hash = ? AND revoked_at IS NULL", secret.HashToken(token)))
}

// Devices lists active devices.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+deviceCols+" FROM devices WHERE revoked_at IS NULL ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TouchDevice records contact from a device.
func (s *Store) TouchDevice(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE devices SET last_seen_at = ? WHERE id = ? AND revoked_at IS NULL", s.nowMS(), id)
	return err
}

// SetDeviceCanCreate allows or stops a phone creating and deleting integrations.
func (s *Store) SetDeviceCanCreate(ctx context.Context, id string, allowed bool) (Device, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Device{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE devices SET can_create_integrations = ? WHERE id = ? AND revoked_at IS NULL", allowed, id); err != nil {
		return Device{}, err
	}
	d, err := scanDevice(tx.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM devices WHERE id = ? AND revoked_at IS NULL", id))
	if err != nil {
		return Device{}, err
	}
	return d, tx.Commit()
}

// RevokeDevice ends a device credential at once.
func (s *Store) RevokeDevice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", s.nowMS(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneExpiredAuth removes expired sessions and spent or expired pairing tokens.
func (s *Store) PruneExpiredAuth(ctx context.Context) error {
	now := s.nowMS()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE expires_at <= ?", now); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM pairing_tokens WHERE expires_at <= ? OR used_at IS NOT NULL", now)
	return err
}
