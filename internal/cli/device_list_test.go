package cli

import "testing"

func TestDeviceListingIgnoresHostCaseForStoredDevice(t *testing.T) {
	stored := &deviceRow{
		name:    "Phone",
		url:     "http://token@Phone.local:33057",
		outcome: probeOutcome{reachable: true},
	}
	listing := deviceListing{
		stored: map[string]string{stored.name: stored.url},
		rows:   map[string]*deviceRow{stored.name: stored},
	}
	listing.handle(deviceFoundMsg{
		name:          stored.name,
		url:           formatPublishedHostPort("phone.local.", 33057),
		authenticates: true,
	})
	if rows := listing.visible(); len(rows) != 1 || rows[0] != stored {
		t.Fatalf("expected only the stored device, got:\n%s", listing.table())
	}
}
