package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// maxBytes は取り込む中身の上限です（拡張もカタログも小さい。大きすぎるものは取り違え）。
const maxBytes = 64 << 20

// OS は実際のネットワークと git を使う Fetcher です。
type OS struct {
	// HTTP は GitHub の tar.gz と API を取りに行く口。nil なら http.DefaultClient。
	HTTP interface {
		Do(*http.Request) (*http.Response, error)
	}
	// Getenv は環境変数（GITHUB_TOKEN・GH_TOKEN）。nil なら os.Getenv。
	Getenv func(string) string
	// CodeloadBase・APIBase はテストで差し替える。空なら GitHub。
	CodeloadBase, APIBase string
	// Run は外のコマンド（git・gh）を走らせる。nil なら exec。テストで差し替える。
	Run func(ctx context.Context, dir string, name string, args ...string) ([]byte, error)
}

func (o *OS) getenv(k string) string {
	if o.Getenv != nil {
		return o.Getenv(k)
	}
	return os.Getenv(k)
}

func (o *OS) run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	if o.Run != nil {
		return o.Run(ctx, dir, name, args...)
	}
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = dir
	// 認証を対話で聞かせない（mtb が止まって見える）
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Fetch は元を取ってきます。s.Commit があれば、そのコミットの中身だと確かめられたものだけを返します。
func (o *OS) Fetch(ctx context.Context, s Source) (*Snapshot, error) {
	if s.Commit != "" && !ValidCommit(s.Commit) {
		return nil, fmt.Errorf("%w: %q is not a full 40-hex commit id", ErrCommitMismatch, s.Commit)
	}
	snap, err := o.fetch(ctx, s)
	if err != nil {
		return nil, err
	}
	if s.Commit != "" && snap.Commit != s.Commit {
		return nil, fmt.Errorf("%w: want %s, got %q", ErrCommitMismatch, s.Commit, snap.Commit)
	}
	return snap, nil
}

func (o *OS) fetch(ctx context.Context, s Source) (*Snapshot, error) {
	if owner, repo, ok := s.GitHub(); ok {
		snap, err := o.fetchGitHub(ctx, owner, repo, s)
		if err == nil {
			return snap, nil
		}
		// 取れなければ git に落とす（SSH 鍵や認証ヘルパーで通ることがある）
		gsnap, gerr := o.fetchGit(ctx, s)
		if gerr == nil {
			return gsnap, nil
		}
		return nil, err
	}
	return o.fetchGit(ctx, s)
}

// token は GitHub のトークンです。値を表示しないこと。
func (o *OS) token(ctx context.Context) string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(o.getenv(k)); v != "" {
			return v
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := o.run(cctx, "", "gh", "auth", "token")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (o *OS) do(ctx context.Context, url, token, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mtb")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	var client interface {
		Do(*http.Request) (*http.Response, error)
	} = http.DefaultClient
	if o.HTTP != nil {
		client = o.HTTP
	}
	return client.Do(req)
}

func (o *OS) fetchGitHub(ctx context.Context, owner, repo string, s Source) (*Snapshot, error) {
	codeload, api := o.CodeloadBase, o.APIBase
	if codeload == "" {
		codeload = "https://codeload.github.com"
	}
	if api == "" {
		api = "https://api.github.com"
	}
	ref := s.Ref
	if ref == "" {
		ref = "HEAD"
	}
	// コミットを固定したなら、名前（ref）ではなくそのコミットの tar.gz を取る。
	// 名前で取ってから別の口で sha を聞くと、取った中身と sha が結び付かない
	if s.Commit != "" {
		ref = s.Commit
	}
	url := fmt.Sprintf("%s/%s/%s/tar.gz/%s", codeload, owner, repo, ref)
	// public なら認証なしで取れる。取れなければトークンを付けて取り直す（private）
	resp, err := o.do(ctx, url, "", "")
	token := ""
	if err == nil && resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		if token = o.token(ctx); token != "" {
			resp, err = o.do(ctx, url, token, "")
		}
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub %s: HTTP %d", url, resp.StatusCode)
	}
	files, err := untar(io.LimitReader(resp.Body, maxBytes+1), s.Subdir)
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{Files: files}
	if s.Commit != "" {
		snap.Commit = s.Commit
		return snap, nil
	}
	// commit は取れなくても入れられる（突き合わせが要るときは呼び出し側が断る）
	if r, err := o.do(ctx, fmt.Sprintf("%s/repos/%s/%s/commits/%s", api, owner, repo, ref), token, "application/vnd.github.sha"); err == nil {
		if r.StatusCode == http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 128))
			snap.Commit = strings.TrimSpace(string(b))
		}
		r.Body.Close()
	}
	return snap, nil
}

// untar は GitHub の tar.gz を読みます。根のディレクトリ（repo-ref/）を外し、subdir の中だけを取ります。
func untar(r io.Reader, subdir string) (map[string][]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	total := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := h.Name
		if i := strings.Index(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		rel, ok, err := within(name, subdir)
		if err != nil {
			return nil, err
		}
		if !ok || skip(rel) {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxBytes+1))
		if err != nil {
			return nil, err
		}
		total += len(b)
		if total > maxBytes {
			return nil, fmt.Errorf("too large (over %d MiB)", maxBytes>>20)
		}
		files[rel] = b
	}
	if len(files) == 0 {
		if subdir != "" {
			return nil, fmt.Errorf("%s: %w", subdir, ErrNoFile)
		}
		return nil, ErrNoFile
	}
	return files, nil
}

// gitSafe は git に付ける設定です。file:// と ext::（任意のコマンド）を、サブモジュールや
// リダイレクトの先も含めて使わせない。
func gitSafe() []string {
	return []string{"-c", "protocol.ext.allow=never", "-c", "protocol.file.allow=never"}
}

func (o *OS) fetchGit(ctx context.Context, s Source) (*Snapshot, error) {
	tmp, err := os.MkdirTemp("", "mtb-fetch-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if !ValidURL(s.URL) {
		return nil, fmt.Errorf("%w: %q (only https://, ssh:// and git@host:path are allowed)", ErrBadURL, s.URL)
	}
	args := append(gitSafe(), "clone", "--depth", "1", "--quiet")
	if s.Ref != "" {
		args = append(args, "--branch", s.Ref)
	}
	args = append(args, "--", s.URL, tmp)
	if _, err := o.run(ctx, "", "git", args...); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("git is not installed: %w", err)
		}
		return nil, fmt.Errorf("%w (%v)", ErrNotFound, err)
	}
	snap := &Snapshot{Files: map[string][]byte{}}
	if out, err := o.run(ctx, tmp, "git", "rev-parse", "HEAD"); err == nil {
		snap.Commit = strings.TrimSpace(string(out))
	}
	if s.Commit != "" && snap.Commit != s.Commit {
		// ref が先へ進んでいれば、固定したコミットを直に取りにいく（取れなければ断る）
		if _, err := o.run(ctx, tmp, "git", append(gitSafe(), "fetch", "--depth", "1", "--quiet", "origin", s.Commit)...); err != nil {
			return nil, fmt.Errorf("%w: %s is not at %s and cannot be fetched (%v)", ErrCommitMismatch, s.Commit, s.String(), err)
		}
		if _, err := o.run(ctx, tmp, "git", "checkout", "--quiet", "--detach", s.Commit); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCommitMismatch, err)
		}
		snap.Commit = ""
		if out, err := o.run(ctx, tmp, "git", "rev-parse", "HEAD"); err == nil {
			snap.Commit = strings.TrimSpace(string(out))
		}
		if snap.Commit != s.Commit {
			return nil, fmt.Errorf("%w: want %s, got %q", ErrCommitMismatch, s.Commit, snap.Commit)
		}
	}
	total := 0
	err = filepath.WalkDir(tmp, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(tmp, p)
		rel, ok, err := within(filepath.ToSlash(rel), s.Subdir)
		if err != nil {
			return err
		}
		if !ok || skip(rel) || !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		total += len(b)
		if total > maxBytes {
			return fmt.Errorf("too large (over %d MiB)", maxBytes>>20)
		}
		snap.Files[rel] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(snap.Files) == 0 {
		return nil, fmt.Errorf("%s: %w", s.Subdir, ErrNoFile)
	}
	return snap, nil
}
