// Package specdoc enforces the format rules stated in specs/META.md.
package specdoc

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// specsDir is the spec tree relative to this package directory.
const specsDir = "../../../specs"

var (
	linkRe     = regexp.MustCompile(`\]\(([^)#]+)(?:#[^)]*)?\)`)
	keyFileRe  = regexp.MustCompile("^\\s*- `([^`]+)`")
	h2Re       = regexp.MustCompile(`^## (.+)$`)
	fenceRe    = regexp.MustCompile("^\\s*```")
	pathLikeRe = regexp.MustCompile(`\.(go|ts|tsx|md|yaml|sh|sql)$`)
)

// allSpecFiles returns every .md file under specsDir, relative to specsDir.
func allSpecFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(specsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, rerr := filepath.Rel(specsDir, path)
		if rerr != nil {
			return rerr
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatalf("walk specs: %v", err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no spec files found")
	}
	return files
}

func readSpec(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(specsDir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// stripCode removes fenced code blocks and inline code spans so example links in
// META.md templates are not mistaken for real cross-references.
func stripCode(src string) string {
	var out []string
	inFence := false
	for _, line := range strings.Split(src, "\n") {
		if fenceRe.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		out = append(out, stripInlineCode(line))
	}
	return strings.Join(out, "\n")
}

func stripInlineCode(line string) string {
	var b strings.Builder
	inCode := false
	for _, r := range line {
		if r == '`' {
			inCode = !inCode
			continue
		}
		if !inCode {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// TestIndexSync enforces META.md: "After adding or removing a spec file, update INDEX.md".
func TestIndexSync(t *testing.T) {
	index := stripCode(readSpec(t, "INDEX.md"))
	listed := map[string]bool{}
	for _, m := range linkRe.FindAllStringSubmatch(index, -1) {
		target := strings.TrimSpace(m[1])
		if !strings.HasSuffix(target, ".md") {
			continue
		}
		listed[filepath.ToSlash(filepath.Clean(target))] = true
	}

	tree := map[string]bool{}
	for _, f := range allSpecFiles(t) {
		tree[f] = true
	}

	for f := range tree {
		if !listed[f] {
			t.Errorf("spec file %q is not listed in INDEX.md", f)
		}
	}
	for f := range listed {
		if !tree[f] {
			t.Errorf("INDEX.md lists %q but the file does not exist", f)
		}
	}
}

// TestCrossRefIntegrity enforces META.md: "Cross-references point to existing files".
func TestCrossRefIntegrity(t *testing.T) {
	for _, rel := range allSpecFiles(t) {
		text := stripCode(readSpec(t, rel))
		dir := filepath.Dir(filepath.Join(specsDir, filepath.FromSlash(rel)))

		for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.HasPrefix(target, "http") {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(target))); err != nil {
				t.Errorf("%s: broken cross-reference %q", rel, target)
			}
		}
	}
}

// TestKeyFilePathsExist verifies every path in a Key Files section resolves
// from the repository root, as META.md requires ("Code paths in Key Files are accurate").
func TestKeyFilePathsExist(t *testing.T) {
	repoRoot := filepath.Join(specsDir, "..")

	for _, rel := range allSpecFiles(t) {
		src := readSpec(t, rel)
		inKeyFiles := false
		inFence := false

		for _, line := range strings.Split(src, "\n") {
			if fenceRe.MatchString(line) {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			if strings.HasPrefix(line, "## Key Files") {
				inKeyFiles = true
				continue
			}
			if inKeyFiles && strings.HasPrefix(line, "## ") {
				inKeyFiles = false
			}
			if !inKeyFiles {
				continue
			}
			m := keyFileRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			token := m[1]
			if !strings.Contains(token, "/") && !pathLikeRe.MatchString(token) {
				continue
			}
			if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(token))); err != nil {
				t.Errorf("%s: Key Files entry %q does not exist", rel, token)
			}
		}
	}
}

// parseTemplates extracts the required section headings per document type from
// META.md itself (never a hardcoded second copy of the template).
func parseTemplates(t *testing.T, meta string) map[string][]string {
	t.Helper()
	start := strings.Index(meta, "## Document Formats")
	end := strings.Index(meta, "## Cross-References")
	if start < 0 || end < 0 || end <= start {
		t.Fatal("META.md: cannot locate Document Formats section")
	}
	section := meta[start:end]

	templates := map[string][]string{}
	for _, chunk := range strings.Split(section, "\n### ")[1:] {
		name := chunk
		if i := strings.Index(chunk, "("); i >= 0 {
			name = chunk[:i]
		}
		name = strings.TrimSpace(name)

		blockRe := regexp.MustCompile("(?s)```(?:markdown)?\\n(.*?)\\n```")
		block := blockRe.FindStringSubmatch(chunk)
		if block == nil {
			continue
		}
		var required []string
		for _, line := range strings.Split(block[1], "\n") {
			if !strings.HasPrefix(line, "## ") {
				continue
			}
			heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			if strings.HasPrefix(heading, "[") {
				continue // placeholder such as [Main Content]
			}
			required = append(required, heading)
		}
		templates[name] = required
	}
	if len(templates) == 0 {
		t.Fatal("META.md: no document templates parsed")
	}
	return templates
}

func specType(rel string) string {
	switch {
	case strings.HasPrefix(rel, "architecture/"):
		return "Architecture"
	case strings.HasPrefix(rel, "contracts/"):
		return "Contract"
	case strings.HasPrefix(rel, "decisions/"):
		base := filepath.Base(rel)
		if len(base) > 4 && base[0] >= '0' && base[0] <= '9' {
			return "ADR"
		}
		return ""
	case strings.HasPrefix(rel, "domains/"):
		if filepath.Base(rel) == "README.md" || strings.Count(rel, "/") == 1 {
			return "Domain README"
		}
		return "Domain Detail"
	}
	return ""
}

// TestTemplateConformance enforces META.md: "All sections from the template are present".
func TestTemplateConformance(t *testing.T) {
	templates := parseTemplates(t, readSpec(t, "META.md"))

	for _, rel := range allSpecFiles(t) {
		docType := specType(rel)
		if docType == "" {
			continue
		}
		required, ok := templates[docType]
		if !ok {
			t.Errorf("%s: no template %q parsed from META.md", rel, docType)
			continue
		}

		var headings []string
		for _, line := range strings.Split(readSpec(t, rel), "\n") {
			if m := h2Re.FindStringSubmatch(line); m != nil {
				headings = append(headings, strings.TrimSpace(m[1]))
			}
		}
		indexOf := map[string]int{}
		for i, h := range headings {
			if _, seen := indexOf[h]; !seen {
				indexOf[h] = i
			}
		}

		last := -1
		for _, sec := range required {
			pos, present := indexOf[sec]
			if !present {
				t.Errorf("%s (%s): missing required section %q", rel, docType, sec)
				continue
			}
			if pos <= last {
				t.Errorf("%s (%s): section %q is out of template order", rel, docType, sec)
			}
			last = pos
		}
	}
}
