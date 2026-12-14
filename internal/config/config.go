package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ModeDev uses a default admin/admin account on first run.
// ModeProd generates a random admin password on first run.
const (
	ModeDev  = "dev"
	ModeProd = "prod"
)

// Config is persisted as JSON under the user's config directory.
// User accounts, the JWT secret and history live in the SQLite database.
type Config struct {
	Listen     string            `json:"listen"`             // e.g. "127.0.0.1:8080"
	FileRoot   string            `json:"file_root"`          // root directory the file manager is jailed to
	Mode       string            `json:"mode"`               // "dev" or "prod"
	DBPath     string            `json:"db_path"`            // SQLite database file
	SDKRoot    string            `json:"sdk_root"`           // SDK/runtime install root; empty = <data>/sdks
	SecPath    string            `json:"sec_path"`           // security entrance path prefix; empty = disabled
	SecErrCode int               `json:"sec_err_code"`       // HTTP status returned for non-entrance paths; 0 = 404
	Lang       string            `json:"lang"`               // UI language: "zh"/"en"; empty = auto (system locale)
	Captcha    bool              `json:"captcha"`            // require image captcha on login
	SiteDir    string            `json:"site_dir"`           // default site/project working directory
	BackupDir  string            `json:"backup_dir"`         // default backup directory
	ComposeDir string            `json:"compose_dir"`        // default docker compose project directory
	DBCreds    map[string]DBCred `json:"db_creds,omitempty"` // saved DB connection credentials (mysql/redis)
	UpdateURL  string            `json:"update_url"`         // self-update manifest URL; empty = update check disabled

	path string `json:"-"`
}

// DBCred holds a saved database connection.
type DBCred struct {
	User string `json:"user,omitempty"`
	Pass string `json:"pass,omitempty"`
	Addr string `json:"addr,omitempty"` // host for redis
	Port int    `json:"port,omitempty"` // port for redis
	DB   int    `json:"db,omitempty"`   // redis logical db
}

// Dir returns the panel data directory: the process working directory
// (project dir for both `go run` and deployed binaries), falling back to
// ~/.config/panel when the cwd is unavailable.
func Dir() (string, error) {
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return wd, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "panel"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "panel"), nil
}

// Path returns the default config file location.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LegacyDir returns the pre-unification location (os.UserConfigDir()/panel).
func LegacyDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "panel"), nil
}

// legacyDirs lists all historical data locations, deduplicated.
func legacyDirs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(d string) {
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if d, err := LegacyDir(); err == nil {
		add(d)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".config", "panel"))
	}
	return out
}

// MigrateLegacy copies config.json and panel.db* files from any legacy
// directory into dir, without overwriting files that already exist.
func MigrateLegacy(dir string) {
	for _, legacy := range legacyDirs() {
		if legacy == dir {
			continue
		}
		entries, err := os.ReadDir(legacy)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if name != "config.json" && !strings.HasPrefix(name, "panel.db") {
				continue
			}
			dst := filepath.Join(dir, name)
			if _, err := os.Stat(dst); err == nil {
				continue
			}
			data, err := os.ReadFile(filepath.Join(legacy, name))
			if err != nil {
				continue
			}
			os.MkdirAll(dir, 0o700)
			os.WriteFile(dst, data, 0o600)
		}
	}
}

// FixLegacyPaths rewrites DBPath when it points inside a legacy data dir.
func (c *Config) FixLegacyPaths() {
	sep := string(os.PathSeparator)
	for _, ld := range legacyDirs() {
		if c.DBPath == ld || strings.HasPrefix(c.DBPath, ld+sep) {
			c.DBPath = filepath.Join(c.Dir(), "panel.db")
			return
		}
	}
}

// Load reads the config file, returning a zero Config when it does not exist.
func Load(path string) (*Config, error) {
	c := &Config{path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	c.path = path
	return c, nil
}

// Save writes the config atomically (tmp file + rename).
func (c *Config) Save() error {
	if c.path == "" {
		return fmt.Errorf("config path not set")
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// Dir returns the directory containing the config file.
func (c *Config) Dir() string {
	if c.path == "" {
		return "."
	}
	return filepath.Dir(c.path)
}

// GeneratePassword returns a random 16-char alphanumeric password.
func GeneratePassword() (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, len(buf))
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

// GenerateSecret returns a random hex secret.
func GenerateSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
