package bulkloagen

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/as47526/bulk-loagen/pkg/config"
)

const v2Token = "nbt_abc123.secret"

// fakeNetBox answers like NetBox 4.7 (shapes taken from a live 4.7.7 instance) and records the
// authentication it received.
type fakeNetBox struct {
	*httptest.Server
	auth    []string
	cookies []string
	// accept decides whether a request is authenticated.
	accept func(r *http.Request) bool
}

var fakeObjects = map[string]string{
	"/api/dcim/devices/149/": `{"id":149,"url":"x","display":"PP-01","name":"PP-01",
		"device_type":{"id":7,"model":"24 LC"},"role":{"id":3,"name":"Patchpanel","slug":"patchpanel"},
		"tenant":null,"site":{"id":4,"name":"Example Datacenter Berlin","slug":"dc-berlin"},
		"location":{"id":7,"name":"Hall 1"},"rack":{"id":6,"name":"R01C01"},"position":44.0,"face":{"value":"front"},
		"status":{"value":"active","label":"Active"},"custom_fields":{},"tags":[],"new_field_in_4_8":{"x":1}}`,
	"/api/dcim/devices/150/": `{"id":150,"name":"Loose","tenant":{"id":11,"name":"Customer","slug":"customer"},
		"site":{"id":4,"name":"Example Datacenter Berlin","slug":"dc-berlin"},"rack":null,"position":null}`,
	"/api/dcim/rear-ports/2/": `{"id":2,"name":"Fiber 2","label":"","device":{"id":149,"name":"PP-01"},
		"type":{"value":"lc-upc","label":"LC/UPC"},"positions":1,"front_ports":[{"position":1,"front_port":19,"front_port_position":1}],
		"cable":null,"mark_connected":false}`,
	"/api/dcim/rear-ports/9/": `{"id":9,"name":"LINE","device":{"id":150,"name":"Loose"},"positions":18}`,
	"/api/dcim/racks/6/": `{"id":6,"name":"R01C01","facility_id":"CAGE 0042",
		"tenant":{"id":10,"name":"Example Networks GmbH","slug":"example-networks"}}`,
	"/api/dcim/sites/4/": `{"id":4,"name":"Example Datacenter Berlin","slug":"dc-berlin","facility":"BER1"}`,
}

// three ports in id order with names that sort differently by text and by number
var fakePorts = []string{
	`{"id":2,"name":"Fiber 2","label":"","device":{"id":149,"name":"PP-01"},"cable":null,"mark_connected":false}`,
	`{"id":3,"name":"Fiber 10","label":"to cage 7","device":{"id":149,"name":"PP-01"},"cable":{"id":5,"display":"#5"},"mark_connected":false}`,
	`{"id":4,"name":"Fiber 1","label":"","device":{"id":149,"name":"PP-01"},"cable":null,"mark_connected":true}`,
}

func newFakeNetBox(t *testing.T) *fakeNetBox {
	t.Helper()
	f := &fakeNetBox{accept: func(*http.Request) bool { return true }}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.cookies = append(f.cookies, r.Header.Get("Cookie"))
		if !f.accept(r) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"Authentication credentials were not provided."}`)
			return
		}
		if r.URL.Path == "/api/dcim/rear-ports/" {
			f.list(w, r)
			return
		}
		body, ok := fakeObjects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"detail":"No Device matches the given query."}`)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(f.Close)
	return f
}

// list pages through fakePorts with limit and offset, as NetBox does.
func (f *fakeNetBox) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var results []string
	if q.Get("device_id") == "149" {
		results = fakePorts
	}
	var limit, offset int
	_, _ = fmt.Sscan(q.Get("limit"), &limit)
	_, _ = fmt.Sscan(q.Get("offset"), &offset)
	end := min(offset+limit, len(results))
	page := []string{}
	if offset < len(results) {
		page = results[offset:end]
	}
	fmt.Fprintf(w, `{"count":%d,"next":null,"previous":null,"results":[%s]}`, len(results), strings.Join(page, ","))
}

const tenantsYAML = `
tenants:
  example-networks:
    name: Example Networks GmbH
    short: Example
    street: Example Street 1
    city: 10115 Berlin
    noc: Example NOC
    email: noc@example.net
    expirydays: 30
`

func newService(t *testing.T, nb *fakeNetBox, extra string) *Service {
	t.Helper()
	host := strings.TrimPrefix(nb.URL, "http://")
	cfg, err := config.Parse([]byte("netbox-host: " + host + "\nnetbox-scheme: http\nbase-path: /loa\n" + extra + tenantsYAML))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(cfg, "bulk-loagen", "test")
	if err != nil {
		t.Fatal(err)
	}
	svc.nb.PageSize = 2 // forces two pages for the three fake ports
	return svc
}

func get(t *testing.T, svc *Service, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

func TestDevicePageListsAllPortsInNaturalOrder(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")

	rec := get(t, svc, "/loa/devices/149?rear_port=3", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	i1, i2, i10 := strings.Index(body, ">Fiber 1"), strings.Index(body, ">Fiber 2"), strings.Index(body, ">Fiber 10")
	if i1 < 0 || i2 < 0 || i10 < 0 || i1 > i2 || i2 > i10 {
		t.Errorf("ports missing or not in natural order (%d, %d, %d):\n%s", i1, i2, i10, body)
	}
	if !strings.Contains(body, `<option value="3" selected>Fiber 10 (to cage 7) · cable documented</option>`) {
		t.Errorf("preselected port or cable hint missing:\n%s", body)
	}
	if !strings.Contains(body, "Example Networks GmbH") {
		t.Error("sender from the rack tenant missing")
	}
	for _, a := range nb.auth {
		if a != "Bearer "+v2Token {
			t.Errorf("v2 token sent as %q", a)
		}
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP header %q", csp)
	}
	// upstream path still works
	if rec := get(t, svc, "/loa/api/v1/devices/149", nil); rec.Code != http.StatusOK {
		t.Errorf("upstream device path: status %d", rec.Code)
	}
}

func TestV1TokenUsesTokenScheme(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: 0123456789abcdef\n")
	get(t, svc, "/loa/devices/149", nil)
	if len(nb.auth) == 0 || nb.auth[0] != "Token 0123456789abcdef" {
		t.Errorf("v1 token sent as %q", nb.auth)
	}
}

func TestLOAPDF(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")

	q := url.Values{"port": {"2"}, "partner": {"Müller & Söhne GmbH"}, "partner_street": {"Straße 1"}, "partner_city": {"80331 München"}}
	rec := get(t, svc, "/loa/api/v1/loa/rear-ports?"+q.Encode(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Errorf("content type %q", ct)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
		t.Error("body is not a PDF")
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment; filename=LOA_MuellerSoehneGmbH_") || !strings.HasSuffix(cd, "_ExampleDatacenterBerlin.pdf") {
		t.Errorf("content disposition %q", cd)
	}
}

func TestLOAInputErrors(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")
	long := strings.Repeat("x", maxFieldLen+1)
	for name, target := range map[string]string{
		"no port":       "/loa/api/v1/loa/rear-ports?partner=X",
		"bad port":      "/loa/api/v1/loa/rear-ports?port=abc&partner=X",
		"no partner":    "/loa/api/v1/loa/rear-ports?port=2&partner=+",
		"long partner":  "/loa/api/v1/loa/rear-ports?port=2&partner=" + long,
		"newline":       "/loa/api/v1/loa/rear-ports?port=2&partner=a%0Ab",
		"bad device id": "/loa/devices/0",
	} {
		if rec := get(t, svc, target, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	if len(nb.auth) != 0 {
		t.Errorf("invalid input reached NetBox %d times", len(nb.auth))
	}
}

func TestLOANeedsRack(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")
	if rec := get(t, svc, "/loa/api/v1/loa/rear-ports?port=9&partner=X", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status %d, want 422", rec.Code)
	}
}

func TestUnknownTenant(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")
	rec := get(t, svc, "/loa/devices/150", nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "&#34;customer&#34;") {
		t.Errorf("status %d: %s", rec.Code, rec.Body)
	}
}

func TestNotFound(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")
	if rec := get(t, svc, "/loa/devices/999", nil); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
}

func TestForwardAuth(t *testing.T) {
	nb := newFakeNetBox(t)
	nb.accept = func(r *http.Request) bool {
		return r.Header.Get("Cookie") == "sessionid=s3ss10n" || r.Header.Get("Authorization") == "Bearer "+v2Token
	}
	svc := newService(t, nb, "netbox-auth: forward\nnetbox-public-url: https://netbox.example/\n")

	t.Run("no credentials redirect to the NetBox login", func(t *testing.T) {
		rec := get(t, svc, "/loa/devices/149?rear_port=2", nil)
		want := "https://netbox.example/login/?next=" + url.QueryEscape("/loa/devices/149?rear_port=2")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Errorf("status %d location %q, want 303 %q", rec.Code, rec.Header().Get("Location"), want)
		}
	})

	t.Run("only the session cookie is passed on", func(t *testing.T) {
		nb.cookies = nil
		rec := get(t, svc, "/loa/devices/149", http.Header{"Cookie": {"csrftoken=abc; sessionid=s3ss10n; other=1"}})
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		for _, c := range nb.cookies {
			if c != "sessionid=s3ss10n" {
				t.Errorf("cookie passed on as %q", c)
			}
		}
	})

	t.Run("API token of the caller is passed on", func(t *testing.T) {
		rec := get(t, svc, "/loa/devices/149", http.Header{"Authorization": {"Bearer " + v2Token}})
		if rec.Code != http.StatusOK {
			t.Errorf("status %d", rec.Code)
		}
	})

	t.Run("refused session gives 403 with login link", func(t *testing.T) {
		rec := get(t, svc, "/loa/devices/149", http.Header{"Cookie": {"sessionid=expired"}})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "https://netbox.example/login/?next=") {
			t.Errorf("status %d: %s", rec.Code, rec.Body)
		}
	})
}

func TestTokenRefused(t *testing.T) {
	nb := newFakeNetBox(t)
	nb.accept = func(*http.Request) bool { return false }
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")
	if rec := get(t, svc, "/loa/devices/149", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("status %d, want 502", rec.Code)
	}
}

func TestStaticHealthAndRedirects(t *testing.T) {
	nb := newFakeNetBox(t)
	svc := newService(t, nb, "netbox-token: "+v2Token+"\n")
	for target, want := range map[string]int{
		"/loa/":                 http.StatusOK,
		"/loa/healthz":          http.StatusOK,
		"/loa/static/style.css": http.StatusOK,
		"/loa/static/logo.png":  http.StatusOK,
		"/loa/static/":          http.StatusNotFound,
		"/loa":                  http.StatusMovedPermanently,
		"/loa/devices?id=149":   http.StatusSeeOther,
		"/loa/devices?id=x":     http.StatusBadRequest,
		"/other":                http.StatusNotFound,
	} {
		if rec := get(t, svc, target, nil); rec.Code != want {
			t.Errorf("%s: status %d, want %d", target, rec.Code, want)
		}
	}
	if len(nb.auth) != 0 {
		t.Errorf("start page, health or static files called NetBox %d times", len(nb.auth))
	}
}

func TestNaturalLess(t *testing.T) {
	sorted := []string{"", "1", "01", "2", "10", "Fiber 1", "Fiber 2", "Fiber 10", "Fiber 10a", "Fiber 10b", "a", "b"}
	for i := range sorted {
		for j := range sorted {
			if got, want := naturalLess(sorted[i], sorted[j]), i < j; got != want {
				t.Errorf("naturalLess(%q, %q) = %v, want %v", sorted[i], sorted[j], got, want)
			}
		}
	}
}

func TestFileSafe(t *testing.T) {
	for in, want := range map[string]string{
		"Müller & Söhne GmbH":   "MuellerSoehneGmbH",
		`a"b;c/..\d`:            "abc..d",
		"..":                    "",
		strings.Repeat("x", 80): strings.Repeat("x", 60),
	} {
		if got := fileSafe(in); got != want {
			t.Errorf("fileSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
