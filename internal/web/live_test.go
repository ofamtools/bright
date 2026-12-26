package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Tabs that are already open must give their connection back, or a new page gets none.
func TestOldTabsLetGoOfTheirConnection(t *testing.T) {
	srv := httptest.NewServer(NewServer(nil, nil, nil, nil, "").routes())
	defer srv.Close()
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent { // the one answer after which a browser does not try again
		t.Fatalf("status %d", resp.StatusCode)
	}
}
