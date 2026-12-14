package sync

import "testing"

func TestValidateSetting(t *testing.T) {
	days, _ := findSetting("sync.days")

	tests := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{"giltigt antal dygn", "21", "21", false},
		{"trimmas", " 7 ", "7", false},
		{"noll dygn", "0", "", true},
		{"för många dygn", "500", "", true},
		{"inte ett tal", "många", "", true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := validateSetting(days, test.value)
			if test.wantErr {
				if err == nil {
					t.Fatalf("värdet %q accepterades", test.value)
				}
				return
			}

			if err != nil {
				t.Fatalf("validateSetting: %v", err)
			}
			if got != test.want {
				t.Errorf("value = %q, vill ha %q", got, test.want)
			}
		})
	}
}

func TestValidateSettingBoolAndRegex(t *testing.T) {
	toggle, _ := findSetting("sync.remove_orphans")
	if _, err := validateSetting(toggle, "true"); err != nil {
		t.Errorf("true avvisades: %v", err)
	}
	if _, err := validateSetting(toggle, "ja"); err == nil {
		t.Error("ogiltigt boolvärde accepterades")
	}

	filter, _ := findSetting("sync.organization_filter")
	if _, err := validateSetting(filter, ""); err != nil {
		t.Errorf("tomt filter avvisades: %v", err)
	}
	if _, err := validateSetting(filter, "Sundsvalls Tennisklubb"); err != nil {
		t.Errorf("giltigt filter avvisades: %v", err)
	}
	if _, err := validateSetting(filter, "("); err == nil {
		t.Error("trasigt reguljärt uttryck accepterades")
	}
}

func TestSettingsRegistryHarDefaults(t *testing.T) {
	for _, definition := range settingsRegistry() {
		if definition.Default == "" && definition.Type != "regex" {
			t.Errorf("%s saknar standardvärde", definition.Key)
		}
		if definition.Description == "" {
			t.Errorf("%s saknar beskrivning", definition.Key)
		}
	}
}

func TestUnknownSettingRejected(t *testing.T) {
	if _, ok := findSetting("sync.unknown"); ok {
		t.Error("okänd inställning hittades")
	}
}

func TestVerifyDaysIsSeparateSetting(t *testing.T) {
	base := Config{Days: 21, VerifyAll: true}
	config := applyPolicy(base, map[string]string{
		"sync.days":   "7",
		"verify.days": "183",
	})

	if config.Days != 183 {
		t.Errorf("days = %d, vill ha 183 (verify.days)", config.Days)
	}

	loop := applyPolicy(Config{Days: 21}, map[string]string{
		"sync.days":   "7",
		"verify.days": "183",
	})

	if loop.Days != 7 {
		t.Errorf("loop.days = %d, vill ha 7 (sync.days)", loop.Days)
	}
}
