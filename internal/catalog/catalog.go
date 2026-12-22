// Package catalog は拡張のカタログ（mtb-catalog.json）を読みます。
//
// カタログは Git のリポジトリの根に置いた mtb-catalog.json 1つで、public でも private でもかまいません。
// 拡張の中身はカタログに入れず、どこから取ってくるか（source）だけを書きます。
// 有料かどうか・価格・試用は id.mtbcli.com の製品の登録が正で、カタログには製品 ID（license）しか書きません。
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/fetch"
	"github.com/ideamans/mtb/internal/i18n"
	"github.com/ideamans/mtb/internal/termsafe"
)

// File はカタログのファイル名です。
const File = "mtb-catalog.json"

// OfficialName・OfficialURL は公式のカタログです。最初から登録済みで、外せません。
const (
	OfficialName = "ideamans"
	OfficialURL  = "https://github.com/ideamans/mtb-extensions"
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Catalog は mtb-catalog.json の中身です。
type Catalog struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Extensions  []*Entry `json:"extensions"`
}

// Entry はカタログの拡張1つです。
type Entry struct {
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	Description   string `json:"description,omitempty"`
	DescriptionJa string `json:"descriptionJa,omitempty"`
	Source        Source `json:"source"`
	// License は要るライセンスの製品 ID です（有料の拡張）。
	License  string `json:"license,omitempty"`
	Homepage string `json:"homepage,omitempty"`
}

// Describe は表示言語に合わせた説明です。
func (e *Entry) Describe() string {
	if e.DescriptionJa == "" {
		return e.Description
	}
	return i18n.T(e.DescriptionJa, e.Description)
}

// Source は拡張の置き場です。git（別リポジトリ）か path（カタログと同じリポジトリの中）のどちらか。
type Source struct {
	Git    string `json:"git,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
	Path   string `json:"path,omitempty"`
}

// Resolve は取ってくる元です。path なら、カタログ自身の元（catalogSrc）の中のディレクトリになります。
func (s Source) Resolve(catalogSrc fetch.Source) fetch.Source {
	if s.Git != "" {
		return fetch.Source{URL: s.Git, Ref: s.Ref, Commit: s.Commit}
	}
	sub := strings.Trim(path.Join(catalogSrc.Subdir, s.Path), "/")
	return fetch.Source{URL: catalogSrc.URL, Ref: catalogSrc.Ref, Subdir: sub, Commit: s.Commit}
}

// Parse は mtb-catalog.json を読んで検査します。
func Parse(raw []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf(i18n.T("%s を読み込めません: %w", "cannot read %s: %w"), File, err)
	}
	if !namePattern.MatchString(c.Name) {
		return nil, fmt.Errorf(i18n.T(
			"%s の name %q は英小文字・数字・ハイフンで記述してください",
			"%s: name %q must be lowercase letters, digits and hyphens"), File, c.Name)
	}
	c.Description = termsafe.Line(c.Description)
	seen := map[string]bool{}
	for _, e := range c.Extensions {
		if e == nil || !namePattern.MatchString(e.Name) {
			return nil, errors.New(i18n.T("名前が無い、または名前の形式が正しくない拡張があります", "an extension has no name or a malformed one"))
		}
		if seen[e.Name] {
			return nil, fmt.Errorf(i18n.T("拡張 %s が重複しています", "extension %s appears twice"), e.Name)
		}
		seen[e.Name] = true
		if e.Version != "" && !extension.ValidVersion(e.Version) {
			return nil, fmt.Errorf(i18n.T(
				"拡張 %s の version %q はバージョンの形式（0.4.0）で記述してください",
				"extension %s: version %q must be a version such as 0.4.0"), e.Name, e.Version)
		}
		e.Description, e.DescriptionJa = termsafe.Line(e.Description), termsafe.Line(e.DescriptionJa)
		e.License, e.Homepage = termsafe.Line(e.License), termsafe.Line(e.Homepage)
		if termsafe.Has(e.Source.Git + e.Source.Ref + e.Source.Path) {
			return nil, fmt.Errorf(i18n.T("拡張 %s の source に制御文字があります", "extension %s: source contains control characters"), e.Name)
		}
		hasGit, hasPath := e.Source.Git != "", e.Source.Path != ""
		if hasGit == hasPath {
			return nil, fmt.Errorf(i18n.T(
				"拡張 %s の source には git か path のどちらか1つを記述してください",
				"extension %s: source needs exactly one of git or path"), e.Name)
		}
		if hasGit && !fetch.ValidURL(e.Source.Git) {
			return nil, fmt.Errorf(i18n.T(
				"拡張 %s の git %q は使用できません（https://・ssh://・git@host:path のいずれか）",
				"extension %s: git %q is not allowed (use https://, ssh:// or git@host:path)"), e.Name, e.Source.Git)
		}
		if e.Source.Commit != "" && !fetch.ValidCommit(e.Source.Commit) {
			return nil, fmt.Errorf(i18n.T(
				"拡張 %s の commit %q は40桁の16進数（小文字）で記述してください（短縮形は使用できません）",
				"extension %s: commit %q must be the full 40-hex id in lowercase (short ids are not accepted)"), e.Name, e.Source.Commit)
		}
		if hasPath {
			p := e.Source.Path
			if path.IsAbs(p) || strings.HasPrefix(path.Clean(p), "..") {
				return nil, fmt.Errorf(i18n.T(
					"拡張 %s の path %q はカタログのリポジトリ内を指定してください",
					"extension %s: path %q must point inside the catalog repository"), e.Name, p)
			}
		}
	}
	return &c, nil
}

// Find は名前で拡張を探します。
func (c *Catalog) Find(name string) *Entry {
	for _, e := range c.Extensions {
		if e.Name == name {
			return e
		}
	}
	return nil
}
