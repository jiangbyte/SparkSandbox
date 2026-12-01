package config

import "testing"

func TestValidateAuthRequiresKeys(t *testing.T) {
	c := Config{}
	c.Sandbox.WorkDir = "/tmp/x"
	c.Auth.Enabled = true
	if err := c.Validate(); err == nil {
		t.Fatal("enabled without keys should fail")
	}
	c.Auth.AccessKeys = []AccessKeyConf{{Id: "demo", Secret: "s"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Auth.Enabled = false
	c.Auth.AccessKeys = nil
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateCallbacks(t *testing.T) {
	c := Config{}
	c.Sandbox.WorkDir = "/tmp/x"
	c.Callbacks = []CallbackConf{{Name: "a", MaxRetries: -1}}
	if err := c.Validate(); err == nil {
		t.Fatal("negative retries")
	}
	c.Callbacks = []CallbackConf{{Name: "a", URL: "https://biz.example/hook"}}
	if err := c.Validate(); err == nil {
		t.Fatal("URL without SignSecret should fail")
	}
	c.Callbacks[0].SignSecret = "out"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	// 空 URL 可无 SignSecret
	c.Callbacks = []CallbackConf{{Name: "skip", URL: ""}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}
