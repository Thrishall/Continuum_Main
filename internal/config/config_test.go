package config

import "testing"

func TestLoad(t *testing.T) {
	good := "a-long-enough-token"
	cases := []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{"defaults", nil, true},
		{"DEMO in capitals", map[string]string{"DEMO": "TRUE"}, true},
		{"DEMO not a boolean", map[string]string{"DEMO": "yes please"}, false},
		{"short token", map[string]string{"ADMIN_TOKEN": "abc"}, false},
		{"repeated token", map[string]string{"ADMIN_TOKEN": good, "VIEWER_TOKEN": good}, false},
		{"bad interval", map[string]string{"SCHEDULE_EVERY": "abc"}, false},
		{"negative interval", map[string]string{"SCHEDULE_EVERY": "-1s"}, false},
		{"live needs an admin token", map[string]string{"DEMO": "false"}, false},
		{"live", map[string]string{"DEMO": "false", "ADMIN_TOKEN": good}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"DEMO", "SCHEDULE_EVERY", "ADMIN_TOKEN", "OPERATOR_TOKEN", "VIEWER_TOKEN"} {
				t.Setenv(k, c.env[k])
			}
			cfg, err := Load()
			if (err == nil) != c.ok {
				t.Fatal(err)
			}
			if c.name == "DEMO in capitals" && !cfg.Demo {
				t.Fatal("demo mode is off")
			}
		})
	}
}
