package sys_config

import "testing"

func TestSessionLimits(t *testing.T) {
	for _, value := range []string{
		`{"access_minutes":0,"refresh_minutes":1440,"max_minutes":4320,"warning_minutes":0}`,
		`{"access_minutes":120,"refresh_minutes":60,"max_minutes":4320,"warning_minutes":3}`,
		`{"access_minutes":120,"refresh_minutes":1440,"max_minutes":2,"warning_minutes":2}`,
		`{"access_minutes":120,"refresh_minutes":1440,"max_minutes":4320,"warning_minutes":-1}`,
		`{"access_minutes":120,"refresh_minutes":1440,"max_minutes":4320}`,
		`{"access_minutes":120,"refresh_minutes":1440,"max_minutes":4320,"warning_minutes":null}`,
		`{"access_minutes":120,"refresh_minutes":1440,"max_minutes":4320,"warning_minutes":0,"idle_minutes":30}`,
	} {
		if err := validateKnownConfigValue(SessionLimitsKey, value); err == nil {
			t.Errorf("invalid session settings accepted: %s", value)
		}
	}
	limits, err := parseSessionLimits(`{"access_minutes":120,"refresh_minutes":1440,"max_minutes":4320,"warning_minutes":3}`)
	if err != nil || limits != DefaultSessionLimits() {
		t.Fatalf("unexpected default session limits %+v, %v", limits, err)
	}
}
