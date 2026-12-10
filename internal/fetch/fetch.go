// Package fetch は、拡張とカタログを Git のリポジトリから取ってきます。
//
// 認証の仕組みは持たず、利用者の手元のものをそのまま使います。
//
//	GitHub          codeload.github.com の tar.gz（git が無くても入る）。トークンは GITHUB_TOKEN・GH_TOKEN、
//	                無ければ gh CLI のログイン。取れなければ git に落とす
//	それ以外        手元の git で clone --depth 1（SSH 鍵・認証ヘルパーは git が自分で解く）
//
// 取ってきた中身はメモリに持ちます（拡張もカタログも小さい）。書き出すのは呼び出し側で、
// テストで差し替えられる口（cmd.Env）を通すためです。
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Source は取ってくる元です。
type Source struct {
	// URL は https://github.com/o/r・git@host:path.git・https://host/path.git のどれか。
	URL string `json:"url"`
	// Ref はタグかブランチ。空なら既定のブランチ。
	Ref string `json:"ref,omitempty"`
	// Subdir はリポジトリの中のディレクトリ。空なら根。
	Subdir string `json:"subdir,omitempty"`
	// Commit は中身を固定するコミット（40桁の16進）。カタログが commit を書いたときだけ入る。
	// 空でなければ、そのコミットの中身だと確かめられたときだけ取ってきたことにする（確かめられなければ断る）。
	// 取ってくるときの指定なので、記録（catalogs.json・.mtb-install.json）には残さない。
	Commit string `json:"-"`
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ValidCommit はコミットの指定が40桁の16進（小文字）かです。短い形は別のコミットと前方一致しうるので断る。
func ValidCommit(c string) bool { return fullSHA.MatchString(c) }

// ErrBadURL は、取ってくる元に使えない URL です（ValidURL）。
var ErrBadURL = errors.New("fetch: unsupported repository URL")

// ErrCommitMismatch は、固定したコミットの中身だと確かめられなかったことです。
var ErrCommitMismatch = errors.New("fetch: could not verify the pinned commit")

// String は `URL[@ref][#subdir]` の形です。
func (s Source) String() string {
	out := s.URL
	if s.Ref != "" {
		out += "@" + s.Ref
	}
	if s.Subdir != "" {
		out += "#" + s.Subdir
	}
	return out
}

var (
	shorthand  = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)$`)
	githubHTTP = regexp.MustCompile(`^https?://github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
	githubSSH  = regexp.MustCompile(`^(?:git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?$`)
)

// Parse は引数を取ってくる元として読みます。Git の元に見えなければ false です
// （手元のディレクトリや、カタログの拡張の名前）。手元のディレクトリかどうかは呼び出し側が先に確かめること。
//
//	owner/repo[@ref][#subdir]              GitHub の短い形
//	https://github.com/owner/repo[@ref][#subdir]
//	git@host:path.git[@ref][#subdir]・ssh://…・https://host/path.git
func Parse(arg string) (Source, bool) {
	arg = strings.TrimSpace(arg)
	var s Source
	if i := strings.Index(arg, "#"); i >= 0 {
		s.Subdir = strings.Trim(path.Clean("/"+arg[i+1:]), "/")
		arg = arg[:i]
	}
	// ref の @ は、URL のホストより後（git@host: の @ と区別する）
	hostEnd := 0
	switch {
	case strings.Contains(arg, "://"):
		rest := arg[strings.Index(arg, "://")+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			hostEnd = strings.Index(arg, "://") + 3 + j
		} else {
			hostEnd = len(arg)
		}
	case strings.HasPrefix(arg, "git@"):
		hostEnd = strings.Index(arg, ":")
	}
	if i := strings.LastIndex(arg, "@"); i > hostEnd && hostEnd >= 0 {
		s.Ref = arg[i+1:]
		arg = arg[:i]
	}
	switch {
	case shorthand.MatchString(arg) && !strings.HasPrefix(arg, "."):
		m := shorthand.FindStringSubmatch(arg)
		s.URL = "https://github.com/" + m[1] + "/" + strings.TrimSuffix(m[2], ".git")
	case ValidURL(arg):
		s.URL = arg
		if m := githubHTTP.FindStringSubmatch(arg); m != nil {
			s.URL = "https://github.com/" + m[1] + "/" + m[2]
		}
	default:
		return Source{}, false
	}
	return s, true
}

// ValidURL は取ってくる元に使ってよい URL かです。https://・ssh://・git@host:path だけを通します。
// git は file://・ext::（任意のコマンドを走らせる）・手元のパス・http://（途中で書き換えられる）も
// 受け付けるので、カタログや引数から来た URL を git に渡す前にここで絞ります。
func ValidURL(u string) bool {
	for _, r := range u {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	switch {
	case strings.HasPrefix(u, "https://"), strings.HasPrefix(u, "ssh://"):
		return len(u) > len("https://") && !strings.Contains(u, "::")
	case strings.HasPrefix(u, "git@"):
		host, _, ok := strings.Cut(strings.TrimPrefix(u, "git@"), ":")
		return ok && scpHost.MatchString(host)
	}
	return false
}

var scpHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// GitHub は GitHub のリポジトリなら owner と repo を返します。
func (s Source) GitHub() (owner, repo string, ok bool) {
	for _, re := range []*regexp.Regexp{githubHTTP, githubSSH} {
		if m := re.FindStringSubmatch(s.URL); m != nil {
			return m[1], m[2], true
		}
	}
	return "", "", false
}

// Snapshot は取ってきた中身です。Files のキーは Subdir からの相対パス（スラッシュ区切り）。
type Snapshot struct {
	Files  map[string][]byte
	Commit string
}

// ReadFile は extension.Load などに渡す読み取りです（dir は無視して相対パスで引く）。
func (s *Snapshot) ReadFile(name string) ([]byte, error) {
	name = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, "\\", "/")), "/")
	if b, ok := s.Files[name]; ok {
		return b, nil
	}
	return nil, fmt.Errorf("%s: %w", name, ErrNoFile)
}

// Fetcher は元から中身を取ってきます。
type Fetcher interface {
	Fetch(ctx context.Context, s Source) (*Snapshot, error)
}

var (
	// ErrNotFound はリポジトリが無いか、見る権限が無いことです（GitHub は private を 404 で返すので区別できない）。
	ErrNotFound = errors.New("fetch: repository not found or not accessible")
	// ErrNoFile は取ってきた中にファイルが無いことです。
	// fs.ErrNotExist を包むので、extension.Load は「任意のファイルが無い」と分かる。
	ErrNoFile = fmt.Errorf("fetch: no such file: %w", fs.ErrNotExist)
)

// skip は取り込まないものです。リポジトリの管理情報と、手元の生成物。
func skip(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".git" || seg == ".DS_Store" || seg == "node_modules" {
			return true
		}
	}
	return false
}

// ErrUnsafeName は、取ってきた中に書き出してはいけない名前のファイルがあったことです。
var ErrUnsafeName = errors.New("fetch: unsafe file name")

// ValidName は取ってきたファイルの相対パス（スラッシュ区切り）が、どの OS でも
// 入れる先の中に収まる名前かを確かめます。
//
// path.Clean はスラッシュしか区切りとみなさないので、`..\..\x` は Clean を素通りし、
// Windows で filepath.FromSlash を通すと親へ抜けます。だから Clean に頼らず、
// バックスラッシュ・コロン（ドライブ名・NTFS の別ストリーム）・NUL と制御文字・
// 絶対パス・`..` の段を名前の時点で断ります。
func ValidName(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") {
		return fmt.Errorf("%w: %q", ErrUnsafeName, rel)
	}
	for _, r := range rel {
		if r == '\\' || r == ':' || r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: %q", ErrUnsafeName, rel)
		}
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: %q", ErrUnsafeName, rel)
		}
	}
	return nil
}

// SafeJoin は dest の下に rel を書き出すパスを返します。ValidName に加えて、
// その OS での解釈（filepath.IsLocal。Windows の予約名なども）と、組み立てた
// パスが dest の下にあることを書く直前に確かめます。
func SafeJoin(dest, rel string) (string, error) {
	if err := ValidName(rel); err != nil {
		return "", err
	}
	local := filepath.FromSlash(path.Clean(rel))
	if !filepath.IsLocal(local) {
		return "", fmt.Errorf("%w: %q", ErrUnsafeName, rel)
	}
	p := filepath.Join(dest, local)
	back, err := filepath.Rel(dest, p)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) || filepath.IsAbs(back) {
		return "", fmt.Errorf("%w: %q", ErrUnsafeName, rel)
	}
	return p, nil
}

// within は rel を subdir の中に限って、subdir からの相対にします。
// 取り込む対象の名前が安全でなければ（ValidName）エラーにします——黙って飛ばすと、
// 作り手の意図と違う中身が入ったことに気づけない。subdir の外のファイルは見ないので、
// 他の場所に変わった名前があっても入れられます。
func within(rel, subdir string) (string, bool, error) {
	clean := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if rel == "" || clean == "" || clean == "." {
		return "", false, nil
	}
	if subdir != "" {
		if !strings.HasPrefix(clean, subdir+"/") {
			return "", false, nil
		}
		clean = strings.TrimPrefix(clean, subdir+"/")
	}
	if err := ValidName(rel); err != nil {
		return "", false, err
	}
	if err := ValidName(clean); err != nil {
		return "", false, err
	}
	return clean, true, nil
}
