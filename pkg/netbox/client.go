// Package netbox is a small read-only client for the parts of the NetBox REST API that bulk-loagen uses.
//
// It decodes only the fields it needs and ignores all others, so new fields and new choice values in
// later NetBox releases do not break it. The generated go-netbox client validates both and has no
// release for NetBox newer than 4.3.
package netbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultPageSize is the page size for list requests (NetBox caps it at MAX_PAGE_SIZE, 1000 by default).
	DefaultPageSize = 500
	maxBody         = 16 << 20
)

var (
	// ErrUnauthorized means NetBox refused the request with HTTP 401 or 403.
	ErrUnauthorized = errors.New("netbox refused the credentials")
	// ErrNotFound means the object does not exist or the credentials may not view it.
	ErrNotFound = errors.New("not found in netbox")
)

// Credentials of the caller, passed on to NetBox when the client has no token of its own.
type Credentials struct {
	Authorization string // Authorization header of the caller (API token)
	Cookie        string // NetBox session cookie of the caller, as "name=value"
}

// Empty reports whether the caller sent no credentials.
func (c Credentials) Empty() bool { return c.Authorization == "" && c.Cookie == "" }

// Ref is a nested (brief) object.
type Ref struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Device is a dcim.device.
type Device struct {
	ID       int      `json:"id"`
	Name     string   `json:"name"`
	Site     *Ref     `json:"site"`
	Rack     *Ref     `json:"rack"`
	Position *float64 `json:"position"`
	Tenant   *Ref     `json:"tenant"`
	Role     *Ref     `json:"role"`
}

// DisplayName is the device name, or a placeholder for unnamed devices.
func (d Device) DisplayName() string {
	if d.Name != "" {
		return d.Name
	}
	return fmt.Sprintf("device %d", d.ID)
}

// RearPort is a dcim.rearport.
type RearPort struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	Label         string `json:"label"`
	Device        Ref    `json:"device"`
	Positions     int    `json:"positions"`
	Cable         *Ref   `json:"cable"`
	MarkConnected bool   `json:"mark_connected"`
}

// Connected reports whether a cable is documented on the port or it is marked as connected.
func (p RearPort) Connected() bool { return p.Cable != nil || p.MarkConnected }

// Rack is a dcim.rack.
type Rack struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	FacilityID string `json:"facility_id"`
	Tenant     *Ref   `json:"tenant"`
}

// Site is a dcim.site.
type Site struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Facility string `json:"facility"`
}

// Client reads from one NetBox instance.
type Client struct {
	baseURL  string
	token    string
	http     *http.Client
	PageSize int
}

// New returns a client for baseURL (scheme://host[:port]). With a token every request uses it; without
// one, each request carries the credentials of the caller.
func New(baseURL, token string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http: &http.Client{
			Timeout: timeout,
			// Never follow a redirect: it would carry the credentials to wherever NetBox points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		PageSize: DefaultPageSize,
	}
}

func (c *Client) authorize(req *http.Request, cred Credentials) {
	if c.token != "" {
		// NetBox 4.5 and later issue v2 tokens ("nbt_<key>.<secret>") that use the Bearer scheme;
		// v1 tokens keep the Token scheme.
		if strings.HasPrefix(c.token, "nbt_") {
			req.Header.Set("Authorization", "Bearer "+c.token)
		} else {
			req.Header.Set("Authorization", "Token "+c.token)
		}
		return
	}
	if cred.Authorization != "" {
		req.Header.Set("Authorization", cred.Authorization)
	}
	if cred.Cookie != "" {
		req.Header.Set("Cookie", cred.Cookie)
	}
}

func (c *Client) get(ctx context.Context, cred Credentials, path string, query url.Values, out any) error {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("GET %s: %w", path, err)
	}
	req.Header.Set("Accept", "application/json")
	c.authorize(req, cred)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return fmt.Errorf("GET %s: reading response: %w", path, err)
	}
	if len(body) > maxBody {
		return fmt.Errorf("GET %s: response larger than %d bytes", path, maxBody)
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("GET %s: HTTP %d%s: %w", path, resp.StatusCode, detail(body), ErrUnauthorized)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("GET %s: %w", path, ErrNotFound)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("GET %s: HTTP %d%s", path, resp.StatusCode, detail(body))
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("GET %s: decoding response: %w", path, err)
	}
	return nil
}

// detail returns the "detail" message of a NetBox error response, shortened.
func detail(body []byte) string {
	var d struct {
		Detail string `json:"detail"`
	}
	if json.Unmarshal(body, &d) != nil || d.Detail == "" {
		return ""
	}
	if len(d.Detail) > 200 {
		d.Detail = d.Detail[:200] + "..."
	}
	return " (" + d.Detail + ")"
}

func getOne[T any](ctx context.Context, c *Client, cred Credentials, kind string, id int) (*T, error) {
	var v T
	if err := c.get(ctx, cred, fmt.Sprintf("/api/dcim/%s/%d/", kind, id), nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// Device reads one device.
func (c *Client) Device(ctx context.Context, cred Credentials, id int) (*Device, error) {
	return getOne[Device](ctx, c, cred, "devices", id)
}

// RearPort reads one rear port.
func (c *Client) RearPort(ctx context.Context, cred Credentials, id int) (*RearPort, error) {
	return getOne[RearPort](ctx, c, cred, "rear-ports", id)
}

// Rack reads one rack.
func (c *Client) Rack(ctx context.Context, cred Credentials, id int) (*Rack, error) {
	return getOne[Rack](ctx, c, cred, "racks", id)
}

// Site reads one site.
func (c *Client) Site(ctx context.Context, cred Credentials, id int) (*Site, error) {
	return getOne[Site](ctx, c, cred, "sites", id)
}

// RearPorts reads all rear ports of a device, page by page.
func (c *Client) RearPorts(ctx context.Context, cred Credentials, deviceID int) ([]RearPort, error) {
	var all []RearPort
	for offset := 0; ; {
		var page struct {
			Count   int        `json:"count"`
			Results []RearPort `json:"results"`
		}
		q := url.Values{
			"device_id": {strconv.Itoa(deviceID)},
			"ordering":  {"id"},
			"limit":     {strconv.Itoa(c.PageSize)},
			"offset":    {strconv.Itoa(offset)},
		}
		if err := c.get(ctx, cred, "/api/dcim/rear-ports/", q, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Results...)
		offset += len(page.Results)
		if len(page.Results) == 0 || offset >= page.Count {
			return all, nil
		}
	}
}
