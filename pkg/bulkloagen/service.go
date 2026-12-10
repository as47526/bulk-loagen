// Package bulkloagen serves the web UI and generates the LOA documents.
package bulkloagen

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/as47526/bulk-loagen/pkg/config"
	"github.com/as47526/bulk-loagen/pkg/netbox"
)

//go:embed templates
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// maxFieldLen limits the partner fields (characters).
const maxFieldLen = 200

// Service is the HTTP handler of bulk-loagen.
type Service struct {
	cfg     *config.Config
	nb      *netbox.Client
	logger  *slog.Logger
	name    string
	version string
	pages   *template.Template
	mux     *http.ServeMux
}

// NewService builds the handler. All routes live under cfg.BasePath.
func NewService(cfg *config.Config, name, version string) (*Service, error) {
	pages, err := template.ParseFS(templateFiles, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parsing templates: %w", err)
	}

	token := ""
	if cfg.NetBoxAuth == config.AuthToken {
		token = cfg.NetBoxToken
	}

	s := &Service{
		cfg:     cfg,
		nb:      netbox.New(cfg.NetBoxURL(), token, cfg.NetBoxTimeout),
		logger:  slog.Default().With("component", name),
		name:    name,
		version: version,
		pages:   pages,
		mux:     http.NewServeMux(),
	}

	b := cfg.BasePath
	s.mux.HandleFunc("GET "+b+"/{$}", s.index)
	s.mux.HandleFunc("GET "+b+"/healthz", s.healthz)
	s.mux.Handle("GET "+b+"/static/", http.StripPrefix(b, noDirListing(http.FileServerFS(staticFiles))))
	s.mux.HandleFunc("GET "+b+"/devices", s.deviceLookup)
	s.mux.HandleFunc("GET "+b+"/devices/{deviceID}", s.devices)
	// Upstream paths, kept for existing custom links in NetBox.
	s.mux.HandleFunc("GET "+b+"/api/v1/devices/{deviceID}", s.devices)
	s.mux.HandleFunc("GET "+b+"/api/v1/loa/rear-ports", s.rearPorts)
	if b != "" {
		s.mux.Handle("GET "+b, http.RedirectHandler(b+"/", http.StatusMovedPermanently))
	}

	return s, nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// ServeHTTP sets the security headers, dispatches the request and logs it.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy",
		"default-src 'none'; img-src 'self'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")

	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	start := time.Now()
	s.mux.ServeHTTP(sw, r)

	if r.URL.Path != s.cfg.BasePath+"/healthz" {
		s.logger.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"duration_ms", time.Since(start).Milliseconds(), "forwarded_for", r.Header.Get("X-Forwarded-For"))
	}
}

func noDirListing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// page holds what every page template needs.
type page struct {
	Title     string
	BasePath  string
	Version   string
	NetBoxURL string
}

func (s *Service) page(title string) page {
	return page{Title: title, BasePath: s.cfg.BasePath, Version: s.version, NetBoxURL: s.cfg.NetBoxPublicURL}
}

type errorPage struct {
	page
	Status   int
	Message  string
	LoginURL string
}

type portOption struct {
	ID        int
	Name      string
	Label     string
	Connected bool
}

type devicePage struct {
	page
	Device    string
	DeviceURL string
	Sender    string
	Ports     []portOption
	Selected  int
}

type indexPage struct {
	page
	ExampleDeviceURL string
}

func (s *Service) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.pages.ExecuteTemplate(&buf, name, data); err != nil {
		s.logger.Error("rendering page", "template", name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Service) showError(w http.ResponseWriter, status int, msg, loginURL string) {
	s.render(w, status, "error.html", errorPage{
		page: s.page(http.StatusText(status)), Status: status, Message: msg, LoginURL: loginURL,
	})
}

func (s *Service) loginURL(r *http.Request) string {
	return s.cfg.NetBoxPublicURL + "/login/?next=" + url.QueryEscape(r.URL.RequestURI())
}

// credentials returns what is passed on to NetBox with netbox-auth forward.
func (s *Service) credentials(r *http.Request) netbox.Credentials {
	if s.cfg.NetBoxAuth != config.AuthForward {
		return netbox.Credentials{}
	}
	cred := netbox.Credentials{Authorization: r.Header.Get("Authorization")}
	if c, err := r.Cookie(s.cfg.NetBoxSessionCookie); err == nil && c.Value != "" {
		cred.Cookie = c.Name + "=" + c.Value
	}
	return cred
}

// fail answers a failed NetBox request.
func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error, what string) {
	switch {
	case errors.Is(err, netbox.ErrUnauthorized) && s.cfg.NetBoxAuth == config.AuthForward:
		if s.credentials(r).Empty() {
			http.Redirect(w, r, s.loginURL(r), http.StatusSeeOther)
			return
		}
		s.showError(w, http.StatusForbidden,
			"NetBox refused the request: the session has expired or you may not view "+what+".", s.loginURL(r))
	case errors.Is(err, netbox.ErrUnauthorized):
		s.logger.Error("netbox refused the service token", "what", what, "error", err)
		s.showError(w, http.StatusBadGateway, "NetBox refused the API token of bulk-loagen.", "")
	case errors.Is(err, netbox.ErrNotFound):
		s.showError(w, http.StatusNotFound, "Not found in NetBox, or not visible to you: "+what+".", "")
	case errors.Is(err, context.Canceled):
		// the client went away
	default:
		s.logger.Error("netbox request failed", "what", what, "error", err)
		s.showError(w, http.StatusBadGateway, "The request to NetBox for "+what+" failed. The service log has the details.", "")
	}
}

func positiveInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}

func (s *Service) index(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusOK, "index.html", indexPage{
		page:             s.page("Bulk Loagen"),
		ExampleDeviceURL: s.cfg.BasePath + "/devices/{deviceID}",
	})
}

func (s *Service) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, "ok\n")
}

// deviceLookup turns the form on the start page into the device URL.
func (s *Service) deviceLookup(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveInt(strings.TrimSpace(r.URL.Query().Get("id")))
	if !ok {
		s.showError(w, http.StatusBadRequest, "The device ID must be a positive number.", "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("%s/devices/%d", s.cfg.BasePath, id), http.StatusSeeOther)
}

// tenantSlug picks the sender: tenant of the device, then of its rack, then "default".
// rack may be nil; it is then read from NetBox when the device has no tenant.
func (s *Service) tenantSlug(ctx context.Context, cred netbox.Credentials, dev *netbox.Device, rack *netbox.Rack) (string, error) {
	if dev.Tenant != nil && dev.Tenant.Slug != "" {
		return dev.Tenant.Slug, nil
	}
	if rack == nil && dev.Rack != nil {
		var err error
		if rack, err = s.nb.Rack(ctx, cred, dev.Rack.ID); err != nil {
			return "", err
		}
	}
	if rack != nil && rack.Tenant != nil && rack.Tenant.Slug != "" {
		return rack.Tenant.Slug, nil
	}
	return "default", nil
}

func (s *Service) noSender(w http.ResponseWriter, slug, device string) {
	s.showError(w, http.StatusUnprocessableEntity, fmt.Sprintf(
		"No LOA sender is configured for the NetBox tenant %q (device %s). Add it under tenants in the configuration.",
		slug, device), "")
}

// sortPorts orders ports by name the way people count: 2 before 10.
func sortPorts(ports []netbox.RearPort) {
	slices.SortStableFunc(ports, func(a, b netbox.RearPort) int {
		switch {
		case naturalLess(a.Name, b.Name):
			return -1
		case naturalLess(b.Name, a.Name):
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

func (s *Service) devices(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveInt(r.PathValue("deviceID"))
	if !ok {
		s.showError(w, http.StatusBadRequest, "The device ID must be a positive number.", "")
		return
	}
	selected, _ := positiveInt(r.URL.Query().Get("rear_port"))
	ctx, cred := r.Context(), s.credentials(r)

	dev, err := s.nb.Device(ctx, cred, id)
	if err != nil {
		s.fail(w, r, err, fmt.Sprintf("device %d", id))
		return
	}
	ports, err := s.nb.RearPorts(ctx, cred, dev.ID)
	if err != nil {
		s.fail(w, r, err, "the rear ports of "+dev.DisplayName())
		return
	}
	sortPorts(ports)

	slug, err := s.tenantSlug(ctx, cred, dev, nil)
	if err != nil {
		s.fail(w, r, err, "the rack of "+dev.DisplayName())
		return
	}
	sender, ok := s.cfg.Tenants[slug]
	if !ok {
		s.noSender(w, slug, dev.DisplayName())
		return
	}

	data := devicePage{
		page:      s.page("LOA for " + dev.DisplayName()),
		Device:    dev.DisplayName(),
		DeviceURL: fmt.Sprintf("%s/dcim/devices/%d/", s.cfg.NetBoxPublicURL, dev.ID),
		Sender:    sender.Name,
		Selected:  selected,
	}
	for _, p := range ports {
		data.Ports = append(data.Ports, portOption{ID: p.ID, Name: p.Name, Label: p.Label, Connected: p.Connected()})
	}
	s.render(w, http.StatusOK, "devices.html", data)
}

// demarcPanel describes where the demarcation panel is: rack (provider name first), unit and device.
func demarcPanel(rack *netbox.Rack, dev *netbox.Device) string {
	label := rack.Name
	if rack.FacilityID != "" && rack.FacilityID != rack.Name {
		label = rack.FacilityID + " (" + rack.Name + ")"
	}
	out := "Rack " + label
	if dev.Position != nil {
		out += fmt.Sprintf(" U%g", *dev.Position)
	}
	return out + " - " + dev.DisplayName()
}

// siteLabel is the facility name the provider uses, with the NetBox site name when it differs.
func siteLabel(site *netbox.Site) string {
	if site.Facility != "" && site.Facility != site.Name {
		return site.Facility + " (" + site.Name + ")"
	}
	return site.Name
}

// fileSafe keeps a file name portable: German umlauts spelt out, then only [A-Za-z0-9._-], no spaces.
func fileSafe(s string) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", "ß", "ss").Replace(s)
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf && (r == '.' || r == '_' || r == '-' ||
			(r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')) {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), ".")
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

// rearPorts generates the LOA for one rear port as a PDF download.
func (s *Service) rearPorts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	portID, ok := positiveInt(q.Get("port"))
	if !ok {
		s.showError(w, http.StatusBadRequest, "Select a rear port.", "")
		return
	}
	partner := strings.TrimSpace(q.Get("partner"))
	street := strings.TrimSpace(q.Get("partner_street"))
	city := strings.TrimSpace(q.Get("partner_city"))
	if partner == "" {
		s.showError(w, http.StatusBadRequest, "The partner name is required.", "")
		return
	}
	for _, v := range []string{partner, street, city} {
		if utf8.RuneCountInString(v) > maxFieldLen || strings.ContainsAny(v, "\r\n\t") {
			s.showError(w, http.StatusBadRequest,
				fmt.Sprintf("Partner fields are single lines of at most %d characters.", maxFieldLen), "")
			return
		}
	}

	ctx, cred := r.Context(), s.credentials(r)
	rp, err := s.nb.RearPort(ctx, cred, portID)
	if err != nil {
		s.fail(w, r, err, fmt.Sprintf("rear port %d", portID))
		return
	}
	dev, err := s.nb.Device(ctx, cred, rp.Device.ID)
	if err != nil {
		s.fail(w, r, err, "the device of rear port "+rp.Name)
		return
	}
	if dev.Rack == nil || dev.Site == nil {
		s.showError(w, http.StatusUnprocessableEntity, fmt.Sprintf(
			"Device %s is not mounted in a rack. A LOA needs the site, rack and unit of the demarcation panel.",
			dev.DisplayName()), "")
		return
	}
	rack, err := s.nb.Rack(ctx, cred, dev.Rack.ID)
	if err != nil {
		s.fail(w, r, err, "the rack of "+dev.DisplayName())
		return
	}
	site, err := s.nb.Site(ctx, cred, dev.Site.ID)
	if err != nil {
		s.fail(w, r, err, "the site of "+dev.DisplayName())
		return
	}

	slug, err := s.tenantSlug(ctx, cred, dev, rack)
	if err != nil {
		s.fail(w, r, err, "the rack of "+dev.DisplayName())
		return
	}
	sender, ok := s.cfg.Tenants[slug]
	if !ok {
		s.noSender(w, slug, dev.DisplayName())
		return
	}

	data := TemplateData{
		Partner:       partner,
		PartnerStreet: street,
		PartnerCity:   city,
		Site:          siteLabel(site),
		DemarcPanel:   demarcPanel(rack, dev),
		DemarcPort:    rp.Name,
		OurName:       sender.Name,
		OurNameShort:  sender.Short,
		OurStreet:     sender.Street,
		OurCity:       sender.City,
		OurNocName:    sender.NOC,
		OurNocEmail:   sender.Email,
		OurNocPhone:   sender.Phone,
		ExpiryDays:    sender.ExpiryDays,
	}
	pdf, err := Generate(data)
	if err != nil {
		s.logger.Error("generating loa", "rear_port", rp.ID, "error", err)
		s.showError(w, http.StatusInternalServerError, "The LOA could not be generated. The service log has the details.", "")
		return
	}

	partnerFile := fileSafe(partner)
	if partnerFile == "" {
		partnerFile = "partner"
	}
	filename := fmt.Sprintf("LOA_%s_%s_%s.pdf", partnerFile, time.Now().Format("2006-01-02"), fileSafe(site.Name))

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Content-Length", strconv.Itoa(pdf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = pdf.WriteTo(w)

	s.logger.Info("loa generated", "rear_port", rp.ID, "port", rp.Name, "device", dev.DisplayName(),
		"site", site.Name, "partner", partner, "tenant", slug)
}
