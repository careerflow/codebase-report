package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Dependency struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	Dev       bool   `json:"dev,omitempty"`
	Manifest  string `json:"manifest"`
}

// ParseManifests reads every dependency manifest found during the walk.
func ParseManifests(root string, paths []string) ([]Dependency, []string) {
	var deps []Dependency
	var notes []string
	seen := map[string]bool{}
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var found []Dependency
		var perr error
		switch base := strings.ToLower(filepath.Base(p)); {
		case base == "package.json":
			found, perr = parsePackageJSON(data)
		case base == "composer.json":
			found, perr = parseComposer(data)
		case strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt"):
			found = parseRequirements(data)
		case base == "pyproject.toml":
			found = parsePyproject(data)
		case base == "pipfile":
			found = parseTOMLSections(data, "PyPI", map[string]bool{"packages": false, "dev-packages": true})
		case base == "cargo.toml":
			found = parseTOMLSections(data, "crates.io", map[string]bool{"dependencies": false, "dev-dependencies": true, "build-dependencies": true})
		case base == "go.mod":
			found = parseGoMod(data)
		case base == "pom.xml":
			found, perr = parsePom(data)
		case base == "build.gradle" || base == "build.gradle.kts":
			found = parseGradle(data)
		case base == "gemfile":
			found = parseGemfile(data)
		case base == "setup.py":
			found = parseSetupPy(data)
		}
		if perr != nil {
			notes = append(notes, fmt.Sprintf("Could not parse %s: %v", rel, perr))
			continue
		}
		for _, d := range found {
			d.Manifest = rel
			key := d.Ecosystem + "|" + strings.ToLower(d.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			deps = append(deps, d)
		}
	}
	sort.Slice(deps, func(i, j int) bool {
		if deps[i].Ecosystem != deps[j].Ecosystem {
			return deps[i].Ecosystem < deps[j].Ecosystem
		}
		if deps[i].Dev != deps[j].Dev {
			return !deps[i].Dev
		}
		return strings.ToLower(deps[i].Name) < strings.ToLower(deps[j].Name)
	})
	return deps, notes
}

func parsePackageJSON(data []byte) ([]Dependency, error) {
	var pj struct {
		Deps     map[string]string `json:"dependencies"`
		Dev      map[string]string `json:"devDependencies"`
		Peer     map[string]string `json:"peerDependencies"`
		Optional map[string]string `json:"optionalDependencies"`
	}
	if err := json.Unmarshal(data, &pj); err != nil {
		return nil, err
	}
	var out []Dependency
	add := func(m map[string]string, dev bool) {
		for n, v := range m {
			out = append(out, Dependency{Ecosystem: "npm", Name: n, Version: v, Dev: dev})
		}
	}
	add(pj.Deps, false)
	add(pj.Peer, false)
	add(pj.Optional, false)
	add(pj.Dev, true)
	return out, nil
}

func parseComposer(data []byte) ([]Dependency, error) {
	var c struct {
		Req map[string]string `json:"require"`
		Dev map[string]string `json:"require-dev"`
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	var out []Dependency
	for n, v := range c.Req {
		if n != "php" && !strings.HasPrefix(n, "ext-") {
			out = append(out, Dependency{Ecosystem: "Packagist", Name: n, Version: v})
		}
	}
	for n, v := range c.Dev {
		out = append(out, Dependency{Ecosystem: "Packagist", Name: n, Version: v, Dev: true})
	}
	return out, nil
}

var pyReqRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)(?:\[[^\]]*\])?\s*(.*)$`)

func pyDep(spec string, dev bool) (Dependency, bool) {
	spec = strings.TrimSpace(strings.SplitN(spec, ";", 2)[0])
	spec = strings.TrimSpace(strings.SplitN(spec, "#", 2)[0])
	if spec == "" || strings.HasPrefix(spec, "-") || strings.Contains(spec, "://") {
		return Dependency{}, false
	}
	m := pyReqRe.FindStringSubmatch(spec)
	if m == nil {
		return Dependency{}, false
	}
	return Dependency{Ecosystem: "PyPI", Name: m[1], Version: strings.TrimSpace(m[2]), Dev: dev}, true
}

func parseRequirements(data []byte) []Dependency {
	var out []Dependency
	for _, line := range strings.Split(string(data), "\n") {
		if d, ok := pyDep(line, false); ok {
			out = append(out, d)
		}
	}
	return out
}

var quotedRe = regexp.MustCompile(`["']([^"']+)["']`)

// parsePyproject handles PEP 621 dependency arrays and Poetry tables.
func parsePyproject(data []byte) []Dependency {
	var out []Dependency
	section := ""
	inArray, arrayDev := false, false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if inArray {
			for _, m := range quotedRe.FindAllStringSubmatch(line, -1) {
				if d, ok := pyDep(m[1], arrayDev); ok {
					out = append(out, d)
				}
			}
			if strings.Contains(line, "]") {
				inArray = false
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[] ")
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch {
		case section == "project" && key == "dependencies",
			strings.HasPrefix(section, "project.optional-dependencies"),
			section == "dependency-groups":
			arrayDev = section != "project"
			for _, m := range quotedRe.FindAllStringSubmatch(val, -1) {
				if d, ok := pyDep(m[1], arrayDev); ok {
					out = append(out, d)
				}
			}
			if strings.HasPrefix(val, "[") && !strings.Contains(val, "]") {
				inArray = true
			}
		case section == "tool.poetry.dependencies" || strings.HasPrefix(section, "tool.poetry.group.") || section == "tool.poetry.dev-dependencies":
			if strings.ToLower(key) == "python" {
				continue
			}
			out = append(out, Dependency{Ecosystem: "PyPI", Name: strings.Trim(key, `"'`), Version: tomlVersion(val),
				Dev: section != "tool.poetry.dependencies"})
		}
	}
	return out
}

var tomlVerRe = regexp.MustCompile(`version\s*=\s*["']([^"']+)["']`)

func tomlVersion(val string) string {
	if strings.HasPrefix(val, "{") {
		if m := tomlVerRe.FindStringSubmatch(val); m != nil {
			return m[1]
		}
		return ""
	}
	return strings.Trim(val, `"' `)
}

// parseTOMLSections reads simple `name = "version"` tables (Cargo, Pipfile).
func parseTOMLSections(data []byte, eco string, sections map[string]bool) []Dependency {
	var out []Dependency
	cur, dev, active := "", false, false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			cur = strings.Trim(line, "[] ")
			// target-specific Cargo tables: [target.'cfg(..)'.dependencies]
			if i := strings.LastIndex(cur, "."); i >= 0 && strings.HasPrefix(cur, "target.") {
				cur = cur[i+1:]
			}
			dev, active = sections[cur]
			continue
		}
		if !active {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out = append(out, Dependency{Ecosystem: eco, Name: strings.Trim(strings.TrimSpace(key), `"'`), Version: tomlVersion(strings.TrimSpace(val)), Dev: dev})
	}
	return out
}

func parseGoMod(data []byte) []Dependency {
	var out []Dependency
	inBlock := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.SplitN(raw, "//", 2)[0])
		indirect := strings.Contains(raw, "// indirect")
		switch {
		case line == "require (":
			inBlock = true
			continue
		case inBlock && line == ")":
			inBlock = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimSpace(strings.TrimPrefix(line, "require "))
		case !inBlock:
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 {
			d := Dependency{Ecosystem: "Go", Name: f[0], Version: f[1]}
			if indirect {
				d.Version += " (indirect)"
			}
			out = append(out, d)
		}
	}
	return out
}

func parsePom(data []byte) ([]Dependency, error) {
	var pom struct {
		Deps []struct {
			Group    string `xml:"groupId"`
			Artifact string `xml:"artifactId"`
			Version  string `xml:"version"`
			Scope    string `xml:"scope"`
		} `xml:"dependencies>dependency"`
	}
	if err := xml.Unmarshal(data, &pom); err != nil {
		return nil, err
	}
	var out []Dependency
	for _, d := range pom.Deps {
		out = append(out, Dependency{Ecosystem: "Maven", Name: d.Group + ":" + d.Artifact, Version: d.Version, Dev: d.Scope == "test"})
	}
	return out, nil
}

var gradleRe = regexp.MustCompile(`^\s*(\w+)\s*\(?\s*["']([^"':]+):([^"':]+)(?::([^"']+))?["']`)

func parseGradle(data []byte) []Dependency {
	var out []Dependency
	for _, line := range strings.Split(string(data), "\n") {
		m := gradleRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		conf := strings.ToLower(m[1])
		if !strings.Contains(conf, "implementation") && !strings.Contains(conf, "api") && !strings.Contains(conf, "compile") &&
			!strings.Contains(conf, "runtime") && !strings.Contains(conf, "kapt") && !strings.Contains(conf, "ksp") {
			continue
		}
		out = append(out, Dependency{Ecosystem: "Maven", Name: m[2] + ":" + m[3], Version: m[4], Dev: strings.HasPrefix(conf, "test")})
	}
	return out
}

var gemRe = regexp.MustCompile(`^\s*gem\s+["']([^"']+)["'](?:\s*,\s*["']([^"']+)["'])?`)

func parseGemfile(data []byte) []Dependency {
	var out []Dependency
	dev := false
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "group") && (strings.Contains(t, ":test") || strings.Contains(t, ":development")) {
			dev = true
		} else if t == "end" {
			dev = false
		}
		if m := gemRe.FindStringSubmatch(line); m != nil {
			out = append(out, Dependency{Ecosystem: "RubyGems", Name: m[1], Version: m[2], Dev: dev})
		}
	}
	return out
}

var installReqRe = regexp.MustCompile(`(?s)install_requires\s*=\s*\[(.*?)\]`)

func parseSetupPy(data []byte) []Dependency {
	var out []Dependency
	m := installReqRe.FindSubmatch(data)
	if m == nil {
		return nil
	}
	for _, q := range quotedRe.FindAllStringSubmatch(string(m[1]), -1) {
		if d, ok := pyDep(q[1], false); ok {
			out = append(out, d)
		}
	}
	return out
}

// DetectLicense names the repo's own licence from its LICENSE file.
func DetectLicense(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if e.IsDir() || !(strings.HasPrefix(n, "license") || strings.HasPrefix(n, "licence") || n == "copying") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		t := strings.ToLower(string(data))
		switch {
		case strings.Contains(t, "gnu affero general public license"):
			return "AGPL-3.0"
		case strings.Contains(t, "gnu lesser general public license"):
			return "LGPL"
		case strings.Contains(t, "gnu general public license") && strings.Contains(t, "version 3"):
			return "GPL-3.0"
		case strings.Contains(t, "gnu general public license"):
			return "GPL-2.0"
		case strings.Contains(t, "apache license") && strings.Contains(t, "version 2.0"):
			return "Apache-2.0"
		case strings.Contains(t, "mozilla public license"):
			return "MPL-2.0"
		case strings.Contains(t, "permission is hereby granted, free of charge"):
			return "MIT"
		case strings.Contains(t, "permission to use, copy, modify, and/or distribute this software for any purpose"):
			return "ISC"
		case strings.Contains(t, "redistribution and use in source and binary forms"):
			if strings.Contains(t, "neither the name") {
				return "BSD-3-Clause"
			}
			return "BSD-2-Clause"
		case strings.Contains(t, "this is free and unencumbered software released into the public domain"):
			return "Unlicense"
		default:
			return "Present, type not recognised (" + e.Name() + ")"
		}
	}
	return ""
}
