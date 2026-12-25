// Package architecture enforces the layering rules documented in
// specs/architecture/layers.md against the real import graph.
package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// serverRoot is the server module root relative to this package directory.
const serverRoot = "../.."

// modulePrefix is the Go module path prefix shared by all internal packages.
const modulePrefix = "github.com/vkochetkov/corvoicer/server/"

// isStdlib reports whether an import path belongs to the Go standard library.
func isStdlib(imp string) bool {
	first := imp
	if i := strings.IndexByte(imp, '/'); i >= 0 {
		first = imp[:i]
	}
	return !strings.Contains(first, ".")
}

// packageImports maps a server-relative package directory (e.g. "internal/service")
// to the imports of its non-test Go files.
func packageImports(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(serverRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != serverRoot && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		rel, rerr := filepath.Rel(serverRoot, filepath.Dir(path))
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		for _, spec := range f.Imports {
			out[rel] = append(out[rel], strings.Trim(spec.Path.Value, `"`))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk server tree: %v", err)
	}
	return out
}

func imports(importsByPkg map[string][]string, pkg string) []string {
	return importsByPkg[pkg]
}

func hasImport(list []string, want string) bool {
	for _, imp := range list {
		if imp == want {
			return true
		}
	}
	return false
}

// TestDomainImportsStdlibOnly enforces "internal/domain imports only the Go standard library".
func TestDomainImportsStdlibOnly(t *testing.T) {
	for _, imp := range imports(packageImports(t), "internal/domain") {
		if !isStdlib(imp) {
			t.Errorf("internal/domain imports non-stdlib package %q", imp)
		}
	}
}

// TestTransportHelpersAreStdlibOnly enforces the "Transport helpers" row:
// server/internal/api imports stdlib only.
func TestTransportHelpersAreStdlibOnly(t *testing.T) {
	for _, imp := range imports(packageImports(t), "internal/api") {
		if !isStdlib(imp) {
			t.Errorf("internal/api imports non-stdlib package %q", imp)
		}
	}
}

// TestConfigIsStdlibOnly enforces the "Config" row: stdlib only.
func TestConfigIsStdlibOnly(t *testing.T) {
	for _, imp := range imports(packageImports(t), "internal/config") {
		if !isStdlib(imp) {
			t.Errorf("internal/config imports non-stdlib package %q", imp)
		}
	}
}

// TestHandlersDoNotImportSQLite enforces "HTTP handlers depend on the service layer
// and never query SQLite directly".
func TestHandlersDoNotImportSQLite(t *testing.T) {
	forbidden := []string{"database/sql", "modernc.org/sqlite", modulePrefix + "internal/repository/sqlite"}
	for _, imp := range imports(packageImports(t), "internal/api/handlers") {
		for _, f := range forbidden {
			if imp == f {
				t.Errorf("internal/api/handlers imports forbidden package %q", imp)
			}
		}
	}
}

// TestServicesDoNotImportSQLiteOrHTTP enforces the Service layer row:
// services depend on repository interfaces, never on sqlite concrete types or transport.
func TestServicesDoNotImportSQLiteOrHTTP(t *testing.T) {
	forbidden := []string{
		"database/sql",
		"modernc.org/sqlite",
		modulePrefix + "internal/repository/sqlite",
		"net/http",
		modulePrefix + "internal/api",
	}
	for _, imp := range imports(packageImports(t), "internal/service") {
		for _, f := range forbidden {
			if imp == f {
				t.Errorf("internal/service imports forbidden package %q", imp)
			}
		}
	}
}

// TestRepositoryInterfacesDoNotImportSQL enforces the Persistence contract row:
// the repository interfaces package stays free of the SQL driver.
func TestRepositoryInterfacesDoNotImportSQL(t *testing.T) {
	for _, imp := range imports(packageImports(t), "internal/repository") {
		if imp == "database/sql" || strings.HasPrefix(imp, "modernc.org/") {
			t.Errorf("internal/repository imports SQL package %q", imp)
		}
	}
}

// TestOnlySQLitePackageImportsDriver enforces "SQL and the SQLite driver live only
// in server/internal/repository/sqlite".
func TestOnlySQLitePackageImportsDriver(t *testing.T) {
	for pkg, list := range packageImports(t) {
		for _, imp := range list {
			if (imp == "modernc.org/sqlite" || imp == "database/sql") && pkg != "internal/repository/sqlite" {
				t.Errorf("package %q imports %q; only internal/repository/sqlite may", pkg, imp)
			}
		}
	}
}

// TestLiveKitAdapterDoesNotImportOuterLayers enforces the External adapter row:
// internal/livekit depends on LiveKit SDKs and internal/domain, not on service/api.
func TestLiveKitAdapterDoesNotImportOuterLayers(t *testing.T) {
	forbidden := []string{
		modulePrefix + "internal/service",
		modulePrefix + "internal/api",
		modulePrefix + "internal/api/handlers",
		modulePrefix + "internal/repository",
		modulePrefix + "internal/repository/sqlite",
	}
	for _, imp := range imports(packageImports(t), "internal/livekit") {
		for _, f := range forbidden {
			if imp == f {
				t.Errorf("internal/livekit imports forbidden package %q", imp)
			}
		}
	}
}

// TestMetricsDoesNotImportOuterLayers enforces the Observability row:
// internal/metrics depends on prometheus/client_golang and the standard
// library only; it defines its own StatsSource interface, satisfied in the
// composition root, and never touches service/api/repository or SQL.
func TestMetricsDoesNotImportOuterLayers(t *testing.T) {
	forbidden := []string{
		"database/sql",
		"modernc.org/sqlite",
		modulePrefix + "internal/service",
		modulePrefix + "internal/api",
		modulePrefix + "internal/api/handlers",
		modulePrefix + "internal/repository",
		modulePrefix + "internal/repository/sqlite",
	}
	for _, imp := range imports(packageImports(t), "internal/metrics") {
		for _, f := range forbidden {
			if imp == f {
				t.Errorf("internal/metrics imports forbidden package %q", imp)
			}
		}
	}
}

// TestMetricsIsImportedOnlyByEntryLayer enforces the observability invariant
// that metric increments stay in the entry layer: no package outside the
// composition root (and the metrics package itself) imports internal/metrics.
func TestMetricsIsImportedOnlyByEntryLayer(t *testing.T) {
	for pkg, list := range packageImports(t) {
		if pkg == "cmd/server" || pkg == "internal/metrics" {
			continue
		}
		for _, imp := range list {
			if imp == modulePrefix+"internal/metrics" {
				t.Errorf("package %q imports internal/metrics; metric wiring belongs in the composition root", pkg)
			}
		}
	}
}

// TestWebRestCallsGoThroughAPIService enforces "Every REST call from the frontend
// goes through web/src/services/api.ts" and "Calling fetch from a component is an anti-pattern".
func TestWebRestCallsGoThroughAPIService(t *testing.T) {
	root := filepath.Join(serverRoot, "..", "web", "src")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !(strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".tsx")) {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if !strings.Contains(string(data), "fetch(") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if rel != "services/api.ts" {
			t.Errorf("web/src/%s calls fetch() directly; REST calls belong in web/src/services/api.ts", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk web tree: %v", err)
	}
}
