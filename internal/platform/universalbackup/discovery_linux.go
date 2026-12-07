//go:build linux

package universalbackup

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var packageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+._-]{0,100}$`)

type Package struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}
type PackagePlan struct {
	Paths     []string `json:"paths"`
	Suggested []string `json:"suggested_paths,omitempty"`
	Omitted   int      `json:"omitted"`
}

func selected(root, p string) (*os.File, error) {
	if !within(root, p) || p != filepath.Clean(p) {
		return nil, ErrSource
	}
	f, e := openRoot(root)
	if e != nil {
		return nil, e
	}
	id, e := mountID(f)
	if e != nil {
		f.Close()
		return nil, e
	}
	rel, e := filepath.Rel(root, p)
	if e != nil {
		f.Close()
		return nil, e
	}
	if rel == "." {
		return f, nil
	}
	for _, part := range strings.Split(rel, "/") {
		next, e := openAt(f, part)
		f.Close()
		if e != nil {
			return nil, e
		}
		f = next
		m, e := mountID(f)
		if e != nil || m != id {
			f.Close()
			return nil, ErrSource
		}
	}
	return f, nil
}
func (s Store) available(p string) bool {
	f, e := selected(s.Root, p)
	if e != nil {
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	return e == nil && (st.IsDir() || st.Mode().IsRegular())
}
func (s Store) readMetadata(p string, max int64) ([]byte, error) {
	f, e := selected(s.Root, p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > max {
		return nil, ErrSource
	}
	r, e := os.Open(fdPath(f))
	if e != nil {
		return nil, e
	}
	defer r.Close()
	data, e := io.ReadAll(io.LimitReader(r, max+1))
	after, se := f.Stat()
	if e != nil || se != nil || int64(len(data)) > max || !same(st, after) || int64(len(data)) != st.Size() {
		return nil, ErrSource
	}
	return data, nil
}
func (s Store) Presets() []Profile {
	result := []Profile{}
	for _, p := range []Profile{
		{"entware", "Entware (/opt)", []string{s.Root}},
		{"routerforge", "RouterForge configuration", []string{filepath.Join(s.Root, "etc/routerforge"), filepath.Join(s.Root, "var/lib/routerforge")}},
	} {
		paths := []string{}
		for _, path := range p.Paths {
			if s.available(path) {
				paths = append(paths, path)
			}
		}
		if len(paths) > 0 {
			p.Paths = paths
			result = append(result, p)
		}
	}
	return result
}
func (s Store) Packages() ([]Package, error) {
	data, e := s.readMetadata(filepath.Join(s.Root, "lib/opkg/status"), 2<<20)
	if e != nil {
		return nil, e
	}
	out := []Package{}
	seen := map[string]bool{}
	var name, version, status string
	flush := func() error {
		if packageName.MatchString(name) && strings.HasSuffix(status, " installed") && !seen[name] {
			if len(out) >= 1024 {
				return ErrLimit
			}
			if len(version) > 128 {
				version = ""
			}
			out = append(out, Package{name, version})
			seen[name] = true
		}
		name = ""
		version = ""
		status = ""
		return nil
	}
	scan := bufio.NewScanner(strings.NewReader(string(data)))
	scan.Buffer(make([]byte, 4096), 64<<10)
	for scan.Scan() {
		l := scan.Text()
		switch {
		case l == "":
			if e = flush(); e != nil {
				return nil, e
			}
		case strings.HasPrefix(l, "Package: "):
			name = strings.TrimSpace(strings.TrimPrefix(l, "Package: "))
		case strings.HasPrefix(l, "Version: "):
			version = strings.TrimSpace(strings.TrimPrefix(l, "Version: "))
		case strings.HasPrefix(l, "Status: "):
			status = strings.TrimSpace(strings.TrimPrefix(l, "Status: "))
		}
	}
	if e = scan.Err(); e != nil {
		return nil, e
	}
	if e = flush(); e != nil {
		return nil, e
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Package-owned regular files only. A package list is not a complete service
// inventory: directories, symlinks, generated files and dependencies are not
// inferred. User may add configuration/state directories to the profile.
func (s Store) PackagePaths(name string) (PackagePlan, error) {
	p := PackagePlan{Paths: []string{}}
	if !packageName.MatchString(name) {
		return p, ErrSource
	}
	rows, e := s.Packages()
	if e != nil {
		return p, e
	}
	found := false
	for _, row := range rows {
		if row.Name == name {
			found = true
			break
		}
	}
	if !found {
		return p, ErrSource
	}
	data, e := s.readMetadata(filepath.Join(s.Root, "lib/opkg/info", name+".list"), 256<<10)
	if e != nil {
		return p, e
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		valid, e := Normalize(s.Root, []string{line}, s.Dir)
		if e != nil {
			p.Omitted++
			continue
		}
		f, e := selected(s.Root, valid[0])
		if e != nil {
			p.Omitted++
			continue
		}
		st, e := f.Stat()
		f.Close()
		if e != nil || !st.Mode().IsRegular() {
			p.Omitted++
			continue
		}
		if len(p.Paths) >= MaxPaths {
			p.Omitted++
			continue
		}
		p.Paths = append(p.Paths, line)
	}
	sort.Strings(p.Paths)
	// Exact package-name directories are suggestions, not ownership proof.
	// Never infer a parent directory or include another package by prefix.
	for _, prefix := range []string{"etc", "var/lib", "share"} {
		candidate := filepath.Join(s.Root, prefix, name)
		if _, err := Normalize(s.Root, []string{candidate}, s.Dir); err == nil && s.available(candidate) {
			p.Suggested = append(p.Suggested, candidate)
		}
	}
	return p, nil
}
