package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"panel/internal/store"
)

const TokenTTL = 12 * time.Hour

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrTokenExpired       = errors.New("token expired")
	ErrTokenInvalid       = errors.New("invalid token")
	// ErrSessionReplaced 表示 token 本身合法但会话已被新登录/登出/改密替换，
	// 前端据此提示"账号已在其他设备登录"而非笼统的失效。
	ErrSessionReplaced = errors.New("session replaced")
)

type claims struct {
	jwt.RegisteredClaims
}

// Manager handles password verification and JWT issuing/validation.
// Accounts are persisted in the SQLite store.
//
// Single-session enforcement: each login issues a JWT carrying a unique jti
// that is persisted as the user's active session id. Validate rejects any
// token whose jti no longer matches, so a new login (or logout/rename)
// instantly revokes every previously issued token.
type Manager struct {
	store  *store.Store
	secret []byte

	sessMu sync.RWMutex
	sess   map[string]string // username -> active session id (JWT jti)
}

func New(st *store.Store, jwtSecret string) *Manager {
	return &Manager{store: st, secret: []byte(jwtSecret), sess: map[string]string{}}
}

// sessionKey is the settings-table key holding the user's active session id.
func sessionKey(username string) string { return "session." + username }

func newSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// sidFor returns the user's currently active session id, consulting the
// in-memory cache first and falling back to the settings table.
func (m *Manager) sidFor(username string) string {
	m.sessMu.RLock()
	sid, ok := m.sess[username]
	m.sessMu.RUnlock()
	if ok {
		return sid
	}
	sid = ""
	if m.store != nil {
		if v, err := m.store.GetSetting(sessionKey(username)); err == nil {
			sid = v
		}
	}
	m.sessMu.Lock()
	m.sess[username] = sid
	m.sessMu.Unlock()
	return sid
}

// HashPassword returns a bcrypt hash suitable for storage.
func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

// Verify checks credentials against the stored bcrypt hash.
func (m *Manager) Verify(username, password string) bool {
	u, err := m.store.UserByName(username)
	if err != nil {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil
}

// SetPassword updates an existing user's password or creates the account.
// 密码长度下限 5 位（按字符计），所有设密入口统一经此校验。
func (m *Manager) SetPassword(username, password string) error {
	if len([]rune(password)) < 5 {
		return fmt.Errorf("密码长度不能少于 5 位")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	return m.store.UpsertUserPassword(username, hash)
}

// Users returns the list of account names.
func (m *Manager) Users() []string {
	names, err := m.store.ListUsernames()
	if err != nil {
		return nil
	}
	return names
}

// IssueToken returns a signed JWT for the user and makes it the user's only
// active session, revoking all previously issued tokens.
func (m *Manager) IssueToken(username string) (string, time.Time, error) {
	sid, err := newSessionID()
	if err != nil {
		return "", time.Time{}, err
	}
	if m.store != nil {
		if err := m.store.SetSetting(sessionKey(username), sid); err != nil {
			return "", time.Time{}, err
		}
	}
	m.sessMu.Lock()
	m.sess[username] = sid
	m.sessMu.Unlock()

	exp := time.Now().Add(TokenTTL)
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        sid,
			Subject:   username,
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	})
	s, err := tok.SignedString(m.secret)
	return s, exp, err
}

// InvalidateSession revokes the user's active session: every token issued so
// far (including legacy jti-less tokens) stops validating. A fresh random id
// is stored so no outstanding token can match it.
func (m *Manager) InvalidateSession(username string) {
	sid, err := newSessionID()
	if err != nil {
		sid = "-"
	}
	if m.store != nil {
		_ = m.store.SetSetting(sessionKey(username), sid)
	}
	m.sessMu.Lock()
	m.sess[username] = sid
	m.sessMu.Unlock()
}

// Validate parses and validates a token, returning the username.
func (m *Manager) Validate(tokenStr string) (string, error) {
	tok, err := jwt.ParseWithClaims(tokenStr, &claims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return m.secret, nil
	})
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return "", ErrTokenExpired
		}
		return "", ErrTokenInvalid
	}
	c, ok := tok.Claims.(*claims)
	if !ok || !tok.Valid || c.Subject == "" {
		return "", ErrTokenInvalid
	}
	// Single-session check: the token's jti must be the user's active session
	// id. Legacy tokens issued before session tracking have an empty jti and
	// pass only while no session has ever been recorded for the user.
	if c.ID != m.sidFor(c.Subject) {
		return "", ErrSessionReplaced
	}
	return c.Subject, nil
}
