package calendar

import (
	"errors"
	"testing"
	"time"

	"github.com/Herrscherd/herrscher-contracts/connector"
)

func windowCall(values map[string]string) connector.OperationCall {
	return connector.OperationCall{Values: values}
}

func TestAWindowReadsItsBoundsAndItsZone(t *testing.T) {
	win, err := readWindow(windowCall(map[string]string{
		paramFrom: "2027-03-28T00:00:00+01:00", paramTo: "2027-03-29T00:00:00+02:00", paramZone: "Europe/Paris",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if win.zone.String() != "Europe/Paris" || !win.to.After(win.from) {
		t.Fatalf("window = %+v", win)
	}
}

func TestAWindowRefusesBadBounds(t *testing.T) {
	cases := map[string]map[string]string{
		"missing from": {paramTo: "2027-03-29T00:00:00Z"},
		"missing to":   {paramFrom: "2027-03-28T00:00:00Z"},
		"not rfc3339":  {paramFrom: "28/03/2027", paramTo: "2027-03-29T00:00:00Z"},
		"empty":        {paramFrom: "2027-03-28T00:00:00Z", paramTo: "2027-03-28T00:00:00Z"},
		"reversed":     {paramFrom: "2027-03-29T00:00:00Z", paramTo: "2027-03-28T00:00:00Z"},
		"over 31 days": {paramFrom: "2027-03-01T00:00:00Z", paramTo: "2027-04-02T00:00:00Z"},
	}
	for name, values := range cases {
		if _, err := readWindow(windowCall(values)); err == nil {
			t.Errorf("%s: readWindow accepted %v", name, values)
		}
	}
}

func TestAZoneOutsideTheIANANamesIsTypedAsUnknown(t *testing.T) {
	for _, zone := range []string{"Mars/Olympus", "Local"} {
		_, err := readWindow(windowCall(map[string]string{
			paramFrom: "2027-03-28T00:00:00Z", paramTo: "2027-03-29T00:00:00Z", paramZone: zone,
		}))
		if !errors.Is(err, ErrZoneUnknown) {
			t.Errorf("zone %q: err = %v, want ErrZoneUnknown", zone, err)
		}
	}
}

func TestAWindowOfExactlyThirtyOneDaysIsAccepted(t *testing.T) {
	_, err := readWindow(windowCall(map[string]string{
		paramFrom: "2027-03-01T00:00:00Z", paramTo: "2027-04-01T00:00:00Z",
	}))
	if err != nil {
		t.Fatalf("31 days: %v", err)
	}
}

func TestAWindowTooLongIsTypedAsSuch(t *testing.T) {
	_, err := readWindow(windowCall(map[string]string{
		paramFrom: "2027-03-01T00:00:00Z", paramTo: "2027-04-02T00:00:00Z",
	}))
	if !errors.Is(err, ErrWindowTooLong) {
		t.Fatalf("err = %v, want ErrWindowTooLong", err)
	}
}

func TestMinutesAreAWholeNumberBetweenOneAndADay(t *testing.T) {
	for _, raw := range []string{"1", "30", "1440"} {
		got, err := readMinutes(windowCall(map[string]string{paramMinutes: raw}))
		if err != nil || got <= 0 {
			t.Errorf("minutes %q: got %v, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "0", "-5", "1441", "1.5", "ten"} {
		if _, err := readMinutes(windowCall(map[string]string{paramMinutes: raw})); !errors.Is(err, ErrMinutesInvalid) {
			t.Errorf("minutes %q: err = %v, want ErrMinutesInvalid", raw, err)
		}
	}
	got, err := readMinutes(windowCall(map[string]string{paramMinutes: "45"}))
	if err != nil || got != 45*time.Minute {
		t.Errorf("45 minutes = %v, %v", got, err)
	}
}

func TestTheZoneDefaultsToUTC(t *testing.T) {
	zone, err := readZone(windowCall(nil))
	if err != nil || zone.String() != "UTC" {
		t.Fatalf("zone = %v, %v", zone, err)
	}
}
