package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
)

// pageOperationsMinimum is the fewest operations the page's table can hold
// and still be read right by this test.
const pageOperationsMinimum = 10

func get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestTheHandlerServesThePageAndItsFiles(t *testing.T) {
	for path, want := range map[string]struct{ mediaType, holds string }{
		"/":                   {"text/html", `<script type="module" src="/page/page.js">`},
		"/page/page.css":      {"text/css", "prefers-color-scheme"},
		"/page/page.js":       {"text/javascript", "EventSource"},
		"/page/view.js":       {"text/javascript", "viewOfStatus"},
		"/page/preview.js":    {"text/javascript", "export class Preview"},
		"/page/printer.glb":   {"", "glTF"},
		"/page/operations.js": {"text/javascript", "export const operations"},
	} {
		answer := get(t, path)
		if answer.Code != http.StatusOK {
			t.Errorf("%s answered %d", path, answer.Code)
			continue
		}
		if mediaType := answer.Header().Get("Content-Type"); !strings.HasPrefix(mediaType, want.mediaType) {
			t.Errorf("%s is served as %q, want %s", path, mediaType, want.mediaType)
		}
		if !strings.Contains(answer.Body.String(), want.holds) {
			t.Errorf("%s does not hold %q", path, want.holds)
		}
	}
	for _, path := range []string{"/status", "/page/missing.js", "/openapi.json"} {
		if answer := get(t, path); answer.Code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 404", path, answer.Code)
		}
	}
	if answer := httptest.NewRecorder(); true {
		Handler().ServeHTTP(answer, httptest.NewRequest(http.MethodPost, "/", nil))
		if answer.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST / answered %d", answer.Code)
		}
	}
}

func TestThePageMakesNoRequestElsewhere(t *testing.T) {
	paths := []string{"/"}
	entries, err := files.ReadDir("page")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		paths = append(paths, AssetPrefix+entry.Name())
	}
	for _, path := range paths {
		if body := get(t, path).Body.String(); strings.Contains(body, "http://") || strings.Contains(body, "https://") || strings.Contains(body, `src="//`) {
			t.Errorf("%s names another origin", path)
		}
	}
}

var (
	tableEntry     = regexp.MustCompile(`(?m)^  ([a-z_]+): \{`)
	entryMethod    = regexp.MustCompile(`method: "([A-Z]+)"`)
	entryPath      = regexp.MustCompile("path: (?:\\(given\\) => )?[\"`]([^\"`?$]*)")
	scriptIdentity = regexp.MustCompile(`(?:attempt\([^,()]+, |\.has\(|pathOf\(|call\()"([a-z_]+)"`)
	markupIdentity = regexp.MustCompile(`data-(?:needs|needs-any|action)="([a-z_ ]+)"`)
)

// pageOperations reads the table in operations.js: each operation the page
// can call, as "METHOD /path" up to the first argument of the path.
func pageOperations(t *testing.T) map[string]string {
	t.Helper()
	script := get(t, "/page/operations.js").Body.String()
	table, _, found := strings.Cut(script[strings.Index(script, "export const operations = {"):], "\n};")
	if !found {
		t.Fatal("operations.js has no operations table")
	}
	starts := tableEntry.FindAllStringSubmatchIndex(table, -1)
	operations := map[string]string{}
	for index, start := range starts {
		end := len(table)
		if index+1 < len(starts) {
			end = starts[index+1][0]
		}
		entry := table[start[0]:end]
		method, path := entryMethod.FindStringSubmatch(entry), entryPath.FindStringSubmatch(entry)
		if method == nil || path == nil {
			t.Fatalf("the entry %q has no method or path", entry)
		}
		operations[table[start[2]:start[3]]] = method[1] + " " + path[1]
	}
	return operations
}

func TestEveryOperationThePageNamesIsInTheAPI(t *testing.T) {
	listed, err := client.Operations(api.Document)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]string{}
	for _, operation := range listed {
		known[operation.ID] = operation.Method + " " + operation.Path
	}
	table := pageOperations(t)
	if len(table) < pageOperationsMinimum {
		t.Fatalf("the table reads as %v", table)
	}
	for identity, call := range table {
		want, isKnown := known[identity]
		if !isKnown {
			t.Errorf("the page names %s, which is not in api/openapi.json", identity)
			continue
		}
		if wantPrefix, _, _ := strings.Cut(want, "{"); call != wantPrefix {
			t.Errorf("the page calls %s as %q, the API has %q", identity, call, want)
		}
	}
	named := map[string]bool{}
	for _, match := range scriptIdentity.FindAllStringSubmatch(get(t, "/page/page.js").Body.String(), -1) {
		named[match[1]] = true
	}
	for _, match := range markupIdentity.FindAllStringSubmatch(get(t, "/").Body.String(), -1) {
		for _, identity := range strings.Fields(match[1]) {
			named[identity] = true
		}
	}
	if len(named) < pageOperationsMinimum {
		t.Fatalf("the page's script and markup read as naming only %v", named)
	}
	for identity := range named {
		if _, inTable := table[identity]; !inTable {
			t.Errorf("the page uses %s, which its operations table does not hold", identity)
		}
	}
}
