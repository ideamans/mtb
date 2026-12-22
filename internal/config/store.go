package config

import (
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/ideamans/mtb/internal/i18n"
)

// Store は設定と認証情報の読み書きの入口です。
type Store struct {
	storage Storage
	env     Environ
	// fromDotEnv は、その変数の値が .env から来たものか（プロセスの環境変数に
	// 無い）を返します。nil なら .env を読んでいません。
	fromDotEnv func(key string) bool
}

// MarkDotEnv は .env から読んだ値を見分ける関数を渡します。
// .env の MTB_BASE_URL がプロファイルの接続先を差し替えないよう、Resolve が使います。
func (s *Store) MarkDotEnv(fromDotEnv func(key string) bool) { s.fromDotEnv = fromDotEnv }

func (s *Store) isFromDotEnv(key string) bool {
	return s.fromDotEnv != nil && s.fromDotEnv(key)
}

// New は Storage と Environ を差し替えられる Store を作ります。
func New(storage Storage, env Environ) *Store {
	if env == nil {
		env = func(string) string { return "" }
	}
	return &Store{storage: storage, env: env}
}

// Open は既定の設定ディレクトリを使う Store を作ります。
func Open(env Environ, home func() (string, error)) (*Store, error) {
	dir, err := DefaultDir(env, home)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("設定ディレクトリを特定できません: %w", "cannot determine the config directory: %w"), err)
	}
	return New(NewDirStorage(dir), env), nil
}

// ConfigPath は config.json の場所です（表示用）。
func (s *Store) ConfigPath() string { return s.storage.Location(ConfigFile) }

// Location は設定ディレクトリの中の name の場所です（監査ログの既定の置き場に使う）。
func (s *Store) Location(name string) string { return s.storage.Location(name) }

// CredentialsPath は credentials.json の場所です（表示用）。
func (s *Store) CredentialsPath() string { return s.storage.Location(CredentialsFile) }

// Load は config.json を読みます。無ければ空の設定を返します。
func (s *Store) Load() (*File, error) {
	f := &File{Profiles: map[string]*Profile{}}
	buf, err := s.storage.Read(ConfigFile)
	if isNotExist(err) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(buf, f); err != nil {
		return nil, fmt.Errorf(i18n.T("%s を読み込めません: %w", "cannot read %s: %w"), s.ConfigPath(), err)
	}
	if f.Profiles == nil {
		f.Profiles = map[string]*Profile{}
	}
	return f, nil
}

// Save は config.json を書きます。
func (s *Store) Save(f *File) error {
	return s.writeJSON(ConfigFile, f, 0o644)
}

// LoadCredentials は credentials.json を読みます。無ければ空を返します。
func (s *Store) LoadCredentials() (map[string]*Credential, error) {
	m := map[string]*Credential{}
	buf, err := s.storage.Read(CredentialsFile)
	if isNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(buf, &m); err != nil {
		return nil, fmt.Errorf(i18n.T("%s を読み込めません: %w", "cannot read %s: %w"), s.CredentialsPath(), err)
	}
	return m, nil
}

// SaveCredentials は credentials.json を 0600 で書きます。
func (s *Store) SaveCredentials(m map[string]*Credential) error {
	return s.writeJSON(CredentialsFile, m, 0o600)
}

// Credential は1プロファイル分の認証情報を返します。無ければ空を返します。
func (s *Store) Credential(profile string) (*Credential, error) {
	m, err := s.LoadCredentials()
	if err != nil {
		return nil, err
	}
	if c, ok := m[profile]; ok && c != nil {
		return c, nil
	}
	return &Credential{}, nil
}

// PutCredential は1プロファイル分の認証情報を保存します。
func (s *Store) PutCredential(profile string, c *Credential) error {
	m, err := s.LoadCredentials()
	if err != nil {
		return err
	}
	m[profile] = c
	return s.SaveCredentials(m)
}

// DeleteCredential は1プロファイル分の認証情報を消します。
func (s *Store) DeleteCredential(profile string) error {
	m, err := s.LoadCredentials()
	if err != nil {
		return err
	}
	if _, ok := m[profile]; !ok {
		return nil
	}
	delete(m, profile)
	return s.SaveCredentials(m)
}

func (s *Store) writeJSON(name string, v any, mode fs.FileMode) error {
	buf, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return s.storage.Write(name, append(buf, '\n'), mode)
}

// Resolve は「フラグ → 環境変数 → プロファイル → 既定値」の順で接続先を決めます。
//
// プロファイルを名指ししたのに設定に無い場合はエラーにします。既定
// （config.json の current）が壊れているだけなら、環境変数だけで動ける
// 余地を残すため素通しします。
func (s *Store) Resolve(o Overrides) (*Resolved, error) {
	f, err := s.Load()
	if err != nil {
		return nil, err
	}

	named := firstNonEmpty(o.Profile, s.env("MTB_PROFILE"))
	name := firstNonEmpty(named, f.Current)
	r := &Resolved{Name: name}

	if name != "" {
		p, ok := f.Profiles[name]
		switch {
		case ok:
			r.FromFile = true
			r.BaseURL = p.BaseURL
			r.ProfileBaseURL = p.BaseURL
			r.AdminURL = p.AdminURL
			r.APIVersion = p.APIVersion
			r.ClientID = p.ClientID
			r.Username = p.Username
			r.SiteID = p.DefaultSiteID
			r.Insecure = p.InsecureSkipVerify
		case named != "":
			return nil, fmt.Errorf(i18n.T(
				"%w: %q。%s を確認するか mtb profile add %s で作成してください",
				"%w: %q. Check %s, or create it with: mtb profile add %s"),
				ErrNoSuchProfile, name, s.ConfigPath(), name)
		}
	}

	// .env の MTB_BASE_URL は、設定ファイルのプロファイルを使っているときには
	// 接続先を差し替えない（食い違えばエラー）。置いてあるファイルひとつで、
	// 保存した認証情報や打ったパスワードの送り先が変わってはいけないためです。
	// プロファイルの外の接続先を使うなら、--base-url か MTB_BASE_URL（プロセスの
	// 環境変数）で明示するか、そのプロファイルを登録して MTB_PROFILE で選びます。
	if env := s.env("MTB_BASE_URL"); r.FromFile && o.BaseURL == "" && env != "" && s.isFromDotEnv("MTB_BASE_URL") &&
		CanonicalBaseURL(env) != CanonicalBaseURL(r.BaseURL) {
		return nil, fmt.Errorf(i18n.T(
			"%w: .env は %s、プロファイル %s は %s です。プロファイルを使う場合は .env から MTB_BASE_URL を削除し、別の接続先なら mtb profile add で登録して MTB_PROFILE で選んでください",
			"%w: .env has %s, but profile %s points to %s. To use the profile, remove MTB_BASE_URL from .env; for another server, register it with mtb profile add and select it with MTB_PROFILE"),
			ErrDotEnvBaseURL, env, name, r.BaseURL)
	}
	r.BaseURL = firstNonEmpty(o.BaseURL, s.env("MTB_BASE_URL"), r.BaseURL)
	// 版はプロファイルに紐づく。MTB_API_VERSION が効くのは、プロファイルを
	// 使わずに MTB_BASE_URL だけでつなぐときだけです。
	if env := s.env("MTB_API_VERSION"); env != "" {
		if r.FromFile {
			if env != firstNonEmpty(r.APIVersion, DefaultAPIVersion) {
				r.IgnoredAPIVersion = env
			}
		} else {
			r.APIVersion = env
		}
	}
	r.APIVersion = firstNonEmpty(r.APIVersion, DefaultAPIVersion)
	r.AdminURL = NormalizeAdminURL(firstNonEmpty(s.env("MTB_ADMIN_URL"), r.AdminURL))
	r.ClientID = firstNonEmpty(o.ClientID, s.env("MTB_CLIENT_ID"), r.ClientID, DefaultClientID)
	r.Username = firstNonEmpty(s.env("MTB_USERNAME"), r.Username)
	r.SiteID = firstNonEmpty(o.SiteID, s.env("MTB_SITE_ID"), r.SiteID)
	if r.Name == "" {
		r.Name = "(env)"
	}

	if r.BaseURL == "" {
		return nil, fmt.Errorf(i18n.T(
			"%w。mtb profile add <名前> --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi で登録するか、MTB_BASE_URL を設定してください",
			"%w. Register one with: mtb profile add <name> --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi, or set MTB_BASE_URL"),
			ErrNoProfile)
	}
	// URL 末尾の /vN は取り除く。版として採るのはプロファイルが無いときだけ
	// （プロファイルの URL は登録時に /vN を落としてあるので、付いているのは
	// --base-url や MTB_BASE_URL で上書きしたときです）。
	base, version := NormalizeBaseURL(r.BaseURL, r.APIVersion)
	r.BaseURL = base
	if !r.FromFile {
		r.APIVersion = version
	}
	return r, nil
}

// ReadFile は設定ディレクトリのファイルをそのまま読みます（利用権のトークンなど）。
func (s *Store) ReadFile(name string) ([]byte, error) { return s.storage.Read(name) }

// WriteFile は設定ディレクトリにファイルを書きます。
func (s *Store) WriteFile(name string, data []byte, mode fs.FileMode) error {
	return s.storage.Write(name, data, mode)
}

// Env は Store が使っている環境変数の読み取りを返します。
// 認証情報以外の環境変数（MTB_PASSWORD など）をコマンド側が読むために使います。
func (s *Store) Env(key string) string { return s.env(key) }
