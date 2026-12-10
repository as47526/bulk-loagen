package netbox

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRedirectIsNotFollowed(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "https://elsewhere.example/steal", http.StatusFound)
	}))
	defer srv.Close()
	c := New(srv.URL, "nbt_a.b", 5*time.Second)
	if _, err := c.Device(context.Background(), Credentials{}, 1); err == nil || hits != 1 {
		t.Errorf("err %v after %d requests, want an error after 1", err, hits)
	}
}

func TestErrorDetailAndKinds(t *testing.T) {
	status := http.StatusForbidden
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"detail":"Invalid v2 token"}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "", 5*time.Second)

	_, err := c.Site(context.Background(), Credentials{Cookie: "sessionid=x"}, 1)
	if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "Invalid v2 token") {
		t.Errorf("403: %v", err)
	}
	status = http.StatusNotFound
	if _, err := c.Rack(context.Background(), Credentials{}, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("404: %v", err)
	}
	status = http.StatusInternalServerError
	if _, err := c.Rack(context.Background(), Credentials{}, 1); err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrUnauthorized) {
		t.Errorf("500: %v", err)
	}
}

func TestNullFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":1,"name":null,"site":{"id":2},"rack":null,"position":null,"tenant":null,"facility_id":null}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "t", 5*time.Second)
	d, err := c.Device(context.Background(), Credentials{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d.DisplayName() != "device 1" || d.Rack != nil || d.Position != nil || d.Tenant != nil {
		t.Errorf("%+v", d)
	}
}
