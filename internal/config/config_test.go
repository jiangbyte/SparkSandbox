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

func TestValidateCallbackParams(t *testing.T) {
	c := Config{}
	c.Sandbox.WorkDir = "/tmp/x"
	c.Callback.MaxRetries = -1
	if err := c.Validate(); err == nil {
		t.Fatal("negative retries")
	}
}
