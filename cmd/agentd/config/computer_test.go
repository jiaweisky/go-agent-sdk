package config

import "testing"

func TestComputerConfigValidate(t *testing.T) {
	var disabled *ComputerConfig
	if err := disabled.Validate(); err != nil {
		t.Fatalf("nil config: %v", err)
	}

	if err := (&ComputerConfig{Enabled: false}).Validate(); err != nil {
		t.Fatalf("disabled config: %v", err)
	}

	if err := (&ComputerConfig{Enabled: true}).Validate(); err == nil {
		t.Fatal("enabled config without an allowlist was accepted")
	}

	enabled := &ComputerConfig{Enabled: true, Allow: []string{"Safari"}}
	if err := enabled.Validate(); err != nil {
		t.Fatalf("allowed config: %v", err)
	}

	all := &ComputerConfig{Enabled: true, AllowAll: true}
	if err := all.Validate(); err != nil {
		t.Fatalf("allowAll config: %v", err)
	}

	bad := &ComputerConfig{Enabled: true, Allow: []string{"Safari"}, Permission: "sometimes"}
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid permission was accepted")
	}

	blank := &ComputerConfig{Enabled: true, Allow: []string{" "}}
	if err := blank.Validate(); err == nil {
		t.Fatal("blank allow entry was accepted")
	}
}

func TestComputerPermissionRule(t *testing.T) {
	cfg := &ComputerConfig{Enabled: true, Allow: []string{"Safari"}, Permission: "ask"}
	rule, ok := cfg.PermissionRule()
	if !ok || rule.Action != "computer_act" || rule.Resource != "*" || string(rule.Effect) != "ask" {
		t.Fatalf("rule = %+v, ok=%v", rule, ok)
	}

	if _, ok := (&ComputerConfig{Enabled: false}).PermissionRule(); ok {
		t.Fatal("disabled config returned a permission rule")
	}

	rules := cfg.PermissionRules()
	if len(rules) != 2 {
		t.Fatalf("rules = %+v", rules)
	}
	if rules[0].Action != "computer_read" || rules[1].Action != "computer_act" {
		t.Fatalf("rules = %+v", rules)
	}
}

func TestServerComponentsValidateComputer(t *testing.T) {
	err := validateServerComponents(Server{
		Name:     "desk",
		Computer: &ComputerConfig{Enabled: true},
	})
	if err == nil {
		t.Fatal("enabled computer block without an allowlist passed server validation")
	}
}
