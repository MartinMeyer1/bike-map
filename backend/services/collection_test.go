package services

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"bike-map/config"
)

// TestAdminAccountSetupLogsNoEmail guarantees the admin's email address
// stays out of the logs, which are exported to a third party.
func TestAdminAccountSetupLogsNoEmail(t *testing.T) {
	app := newAccessTestApp(t)
	var out bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&out)

	cfg := &config.Config{Admin: config.AdminConfig{Email: "owner@example.com", Password: "1234567890"}}
	for range 2 { // created, then updated
		if err := NewCollectionService(cfg, NewAuthService(cfg)).EnsureAdminAccount(app); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(out.String(), "owner@example.com") {
		t.Errorf("logged the email: %s", out.String())
	}
}
