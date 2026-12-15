package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/lab-sample-barcode-chain-custody/internal/custody"
)

func testServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(func(r *custody.Register) (bool, error) {
		return true, r.SetLab(custody.Lab{Name: "Sri Venkateswara Diagnostics", Prefix: "SVL", RequireOperator: true})
	}); err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	server := NewServer(store, ui)
	// A fixed clock so a back-dated scan can be provoked deliberately.
	server.now = func() time.Time { return time.Date(2026, time.December, 15, 7, 0, 0, 0, time.UTC) }
	return server, store
}

func do(t *testing.T, s *Server, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response was not JSON (%d): %s", rec.Code, rec.Body.String())
	}
	return out
}

// registerOneTube runs an intake through the API and returns the accession
// number of the first tube.
func registerOneTube(t *testing.T, s *Server, name, tubeType string) string {
	t.Helper()
	rec := do(t, s, "POST", "/api/intake", `{"name":"`+name+`","sex":"F","ageYears":41,"collectedBy":"Asha","tubes":[{"tubeType":"`+tubeType+`","tests":["CBC"]}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("intake returned %d: %s", rec.Code, rec.Body.String())
	}
	out := decode[struct {
		Tubes  []custody.Tube `json:"tubes"`
		Labels []struct {
			Accession string `json:"accession"`
			URL       string `json:"url"`
		} `json:"labels"`
	}](t, rec)
	if len(out.Tubes) != 1 || len(out.Labels) != 1 {
		t.Fatalf("intake returned %d tubes and %d labels", len(out.Tubes), len(out.Labels))
	}
	return out.Tubes[0].Accession
}

func TestStateAndBoardStartEmptyButNeverNull(t *testing.T) {
	s, store := testServer(t)
	rec := do(t, s, "GET", "/api/state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state returned %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"tubeTypes":[`, `"rejectReasons":[`, `"unresolved":[`, `"stations":[`, `"chain":{`} {
		if !strings.Contains(body, want) {
			t.Errorf("state is missing %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "null") {
		t.Errorf("state contains a null, which the interface will iterate over:\n%s", body)
	}
	if !strings.Contains(body, store.Path()) {
		t.Error("state should say which file it is writing")
	}

	board := do(t, s, "GET", "/api/board", "")
	if board.Code != http.StatusOK || !strings.Contains(board.Body.String(), `"rows":[]`) {
		t.Errorf("board = %d %s", board.Code, board.Body.String())
	}
}

// TestNoRefusalIsEverATwoHundred is the guarantee the whole tool rests on:
// there is no request that cannot be answered which comes back as a success
// with an empty body.
func TestNoRefusalIsEverATwoHundred(t *testing.T) {
	s, _ := testServer(t)
	accession := registerOneTube(t, s, "Lakshmi Narayanan", "serum")
	oneOff := strings.Replace(accession, "000001", "000002", 1)

	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"identify nothing", "GET", "/api/identify?scanned=", "", http.StatusBadRequest, custody.RefusedUnreadable},
		{"identify rubbish", "GET", "/api/identify?scanned=HELLO-WORLD", "", http.StatusBadRequest, custody.RefusedUnreadable},
		{"identify a number one character off", "GET", "/api/identify?scanned=" + oneOff, "", http.StatusBadRequest, custody.RefusedCheckCharacter},
		{"identify a tube nobody registered", "GET", "/api/identify?scanned=SVL-26-900001-" + checkOf(t, "SVL26900001"), "", http.StatusNotFound, custody.RefusedUnknownTube},
		{"identify at a station that does not exist", "GET", "/api/identify?scanned=" + accession + "&station=fridge", "", http.StatusBadRequest, custody.RefusedInvalid},
		{"a label for nothing", "GET", "/api/label.svg?accession=", "", http.StatusBadRequest, custody.RefusedUnreadable},
		{"a label for an unknown tube", "GET", "/api/label.svg?accession=SVL-26-900001-" + checkOf(t, "SVL26900001"), "", http.StatusNotFound, custody.RefusedUnknownTube},
		{"the log of a number that does not check out", "GET", "/api/log?accession=" + oneOff, "", http.StatusBadRequest, custody.RefusedCheckCharacter},
		{"an intake with no name", "POST", "/api/intake", `{"tubes":[{"tubeType":"serum"}]}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"an intake with no tubes", "POST", "/api/intake", `{"name":"Somebody"}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"an intake with an unknown tube type", "POST", "/api/intake", `{"name":"Somebody","tubes":[{"tubeType":"purple"}]}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"a scan of nothing", "POST", "/api/scan", `{"scanned":"","station":"receipt","operator":"Asha"}`, http.StatusBadRequest, custody.RefusedUnreadable},
		{"a scan with no operator", "POST", "/api/scan", `{"scanned":"` + accession + `","station":"receipt"}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"a scan at no station", "POST", "/api/scan", `{"scanned":"` + accession + `","operator":"Asha"}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"a scan of an unknown tube", "POST", "/api/scan", `{"scanned":"SVL-26-900001-` + checkOf(t, "SVL26900001") + `","station":"receipt","operator":"Asha"}`, http.StatusNotFound, custody.RefusedUnknownTube},
		{"a scan out of order", "POST", "/api/scan", `{"scanned":"` + accession + `","station":"analyser","operator":"Ravi"}`, http.StatusConflict, custody.RefusedOutOfOrder},
		{"a rejection with no reason", "POST", "/api/scan", `{"scanned":"` + accession + `","station":"reject","operator":"Asha"}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"settings with no laboratory code", "PUT", "/api/settings", `{"prefix":"","requireOperator":true}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"a tube type with no route", "PUT", "/api/tube-type", `{"code":"plain","label":"Plain","route":[]}`, http.StatusBadRequest, custody.RefusedInvalid},
		{"removing a tube type that is not there", "DELETE", "/api/tube-type?code=nonsense", "", http.StatusBadRequest, custody.RefusedInvalid},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := do(t, s, c.method, c.target, c.body)
			if rec.Code == http.StatusOK {
				t.Fatalf("a request the tool cannot answer came back 200: %s", rec.Body.String())
			}
			if rec.Code != c.wantStatus {
				t.Errorf("status = %d, want %d (%s)", rec.Code, c.wantStatus, rec.Body.String())
			}
			out := decode[struct {
				Error  string `json:"error"`
				Code   string `json:"code"`
				Reason string `json:"reason"`
			}](t, rec)
			if out.Code != c.wantCode {
				t.Errorf("code = %q, want %q (%s)", out.Code, c.wantCode, out.Error)
			}
			if strings.TrimSpace(out.Error) == "" {
				t.Error("a refusal with an empty message is a blank box on somebody's screen")
			}
		})
	}
}

func TestARefusedScanIsStillWrittenToTheLogAndSaved(t *testing.T) {
	s, store := testServer(t)
	accession := registerOneTube(t, s, "Lakshmi Narayanan", "serum")

	rec := do(t, s, "POST", "/api/scan", `{"scanned":"`+accession+`","station":"analyser","operator":"Ravi"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	out := decode[struct {
		Accepted bool              `json:"accepted"`
		Event    custody.ScanEvent `json:"event"`
		Error    string            `json:"error"`
		Code     string            `json:"code"`
	}](t, rec)
	if out.Accepted {
		t.Error("a refused scan must not report itself accepted")
	}
	if out.Event.Seq == 0 || out.Event.Accepted {
		t.Errorf("the response should carry the refused entry as written: %+v", out.Event)
	}
	if out.Error == "" || out.Code != custody.RefusedOutOfOrder {
		t.Errorf("error = %q code = %q", out.Error, out.Code)
	}

	// And it must have reached the file, not only memory.
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("the refused scan was not saved: %v", err)
	}
	if !strings.Contains(string(raw), custody.RefusedOutOfOrder) {
		t.Error("the saved file should hold the refused entry: a refusal is evidence")
	}
}

func TestAWholeRouteThroughTheAPI(t *testing.T) {
	s, _ := testServer(t)
	accession := registerOneTube(t, s, "Lakshmi Narayanan", "serum")

	for _, station := range []string{"receipt", "centrifuge", "analyser", "report"} {
		rec := do(t, s, "POST", "/api/scan", `{"scanned":"`+accession+`","station":"`+station+`","operator":"Asha"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("scan at %s: %d %s", station, rec.Code, rec.Body.String())
		}
		out := decode[struct {
			Accepted bool              `json:"accepted"`
			Describe string            `json:"describe"`
			State    custody.TubeState `json:"state"`
		}](t, rec)
		if !out.Accepted {
			t.Fatalf("scan at %s was not accepted", station)
		}
		if !strings.Contains(out.Describe, "Lakshmi Narayanan") {
			t.Errorf("an accepted scan should name the patient, got %q", out.Describe)
		}
	}

	board := decode[struct {
		Counts custody.Counts `json:"counts"`
	}](t, do(t, s, "GET", "/api/board", ""))
	if board.Counts.Complete != 1 || board.Counts.Tubes != 1 {
		t.Errorf("counts = %+v", board.Counts)
	}

	log := decode[struct {
		Events []custody.ScanEvent `json:"events"`
		Chain  custody.ChainStatus `json:"chain"`
	}](t, do(t, s, "GET", "/api/log?accession="+accession, ""))
	if len(log.Events) != 4 {
		t.Errorf("the log holds %d entries for this tube, want 4", len(log.Events))
	}
	if !log.Chain.Intact || len(log.Chain.Head) != 64 {
		t.Errorf("chain = %+v", log.Chain)
	}
}

func TestLabelEndpointServesAnSVG(t *testing.T) {
	s, _ := testServer(t)
	accession := registerOneTube(t, s, "Lakshmi Narayanan", "serum")
	rec := do(t, s, "GET", "/api/label.svg?accession="+accession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "image/svg+xml") {
		t.Errorf("content type = %q", got)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, "<svg ") || !strings.Contains(body, accession) {
		t.Errorf("that is not a label:\n%s", body[:min(200, len(body))])
	}
	if strings.Contains(body, "<script") {
		t.Error("a label must carry no script")
	}
}

func TestCSVExports(t *testing.T) {
	s, _ := testServer(t)
	accession := registerOneTube(t, s, "Lakshmi Narayanan", "serum")
	if rec := do(t, s, "POST", "/api/scan", `{"scanned":"`+accession+`","station":"receipt","operator":"Asha"}`); rec.Code != http.StatusOK {
		t.Fatalf("scan: %d %s", rec.Code, rec.Body.String())
	}

	log := do(t, s, "GET", "/api/log.csv", "")
	if log.Code != http.StatusOK || !strings.Contains(log.Body.String(), accession) {
		t.Errorf("log.csv = %d %s", log.Code, log.Body.String())
	}
	if strings.Contains(log.Body.String(), "Lakshmi") {
		t.Error("the custody log export must carry no patient name")
	}
	if !strings.Contains(log.Header().Get("Content-Disposition"), "custody-log.csv") {
		t.Error("log.csv should download as a file")
	}

	tubes := do(t, s, "GET", "/api/tubes.csv", "")
	if tubes.Code != http.StatusOK || !strings.Contains(tubes.Body.String(), "Lakshmi Narayanan") {
		t.Errorf("tubes.csv = %d %s", tubes.Code, tubes.Body.String())
	}
}

func TestSettingsAndTubeTypesRoundTrip(t *testing.T) {
	s, _ := testServer(t)
	rec := do(t, s, "PUT", "/api/settings", `{"name":"Guru Labs","prefix":"gl","requireOperator":false,"maxReceiptDelayHours":4}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
	}
	out := decode[struct {
		Lab custody.Lab `json:"lab"`
	}](t, rec)
	if out.Lab.Prefix != "GL" || out.Lab.Name != "Guru Labs" || out.Lab.MaxReceiptDelayHours != 4 || out.Lab.RequireOperator {
		t.Errorf("settings came back as %+v", out.Lab)
	}

	put := do(t, s, "PUT", "/api/tube-type", `{"code":"plain","label":"Plain tube","cap":"white","route":["receipt","analyser"],"note":""}`)
	if put.Code != http.StatusOK {
		t.Fatalf("tube type: %d %s", put.Code, put.Body.String())
	}
	if !strings.Contains(put.Body.String(), `"code":"plain"`) {
		t.Error("the new tube type should be in the state that comes back")
	}
	del := do(t, s, "DELETE", "/api/tube-type?code=plain", "")
	if del.Code != http.StatusOK || strings.Contains(del.Body.String(), `"code":"plain"`) {
		t.Errorf("delete = %d %s", del.Code, del.Body.String())
	}
}

func TestABackDatedScanIsRefusedByTheAPI(t *testing.T) {
	s, _ := testServer(t)
	accession := registerOneTube(t, s, "Lakshmi Narayanan", "serum")
	if rec := do(t, s, "POST", "/api/scan", `{"scanned":"`+accession+`","station":"receipt","operator":"Asha"}`); rec.Code != http.StatusOK {
		t.Fatalf("first scan: %d %s", rec.Code, rec.Body.String())
	}
	// The machine's clock steps back an hour.
	s.now = func() time.Time { return time.Date(2026, time.December, 15, 6, 0, 0, 0, time.UTC) }
	rec := do(t, s, "POST", "/api/scan", `{"scanned":"`+accession+`","station":"centrifuge","operator":"Asha"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), custody.RefusedBackDated) {
		t.Errorf("the refusal should name back-dating: %s", rec.Body.String())
	}
}

func TestMalformedRequestBodies(t *testing.T) {
	s, _ := testServer(t)
	for _, body := range []string{"", "{", `{"name":`, `{"unknown":"field","name":"x"}`, `[]`} {
		rec := do(t, s, "POST", "/api/intake", body)
		if rec.Code == http.StatusOK {
			t.Errorf("POST /api/intake with body %q returned 200", body)
		}
		if !strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("body %q produced no error message: %s", body, rec.Body.String())
		}
	}
}

func TestSecurityHeadersAndTheInterfaceAreServed(t *testing.T) {
	s, _ := testServer(t)
	rec := do(t, s, "GET", "/", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("the interface returned %d", rec.Code)
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestLogLimit(t *testing.T) {
	s, _ := testServer(t)
	for _, bad := range []string{"0", "-1", "abc", "100000"} {
		if rec := do(t, s, "GET", "/api/log?limit="+bad, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("limit=%s returned %d", bad, rec.Code)
		}
	}
	if rec := do(t, s, "GET", "/api/log?limit=5", ""); rec.Code != http.StatusOK {
		t.Errorf("limit=5 returned %d", rec.Code)
	}
}

func TestUrlQueryEscapeHandlesTheSupplementaryCheckCharacter(t *testing.T) {
	cases := map[string]string{
		"SVL-26-000137-H": "SVL-26-000137-H",
		"SVL-26-000137-*": "SVL-26-000137-%2A",
		"a b":             "a%20b",
		"a&b=c":           "a%26b%3Dc",
	}
	for in, want := range cases {
		if got := urlQueryEscape(in); got != want {
			t.Errorf("urlQueryEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

func checkOf(t *testing.T, body string) string {
	t.Helper()
	c, err := custody.CheckCharacter(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(c)
}
