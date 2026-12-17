package cmd

import (
	"testing"

	"github.com/bcollard/keycloak-cli/internal/config"
)

func TestLoginMethod(t *testing.T) {
	cc, pw := config.GrantClientCredentials, config.GrantPassword
	tests := []struct {
		name       string
		flagClient string
		flagUser   string
		envClient  string
		envUser    string
		stored     config.Config
		want       string
	}{
		{name: "nothing set", want: pw},
		{name: "--client-id", flagClient: "kc-cli", want: cc},
		{name: "KC_CLIENT_ID", envClient: "kc-cli", want: cc},
		{name: "--user", flagUser: "admin", stored: config.Config{LoginMethod: cc}, want: pw},
		{name: "KC_ADMIN_USER", envUser: "admin", stored: config.Config{LoginMethod: cc}, want: pw},
		{name: "--client-id beats --user", flagClient: "kc-cli", flagUser: "admin", want: cc},
		{name: "last method: client", stored: config.Config{Username: "admin", ClientID: "kc-cli", LoginMethod: cc}, want: cc},
		{name: "last method: password", stored: config.Config{Username: "admin", ClientID: "kc-cli", LoginMethod: pw}, want: pw},
		{name: "only client-id saved", stored: config.Config{ClientID: "kc-cli"}, want: cc},
		{name: "client-id and username saved", stored: config.Config{ClientID: "kc-cli", Username: "admin"}, want: pw},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loginClientID, loginUser = tt.flagClient, tt.flagUser
			t.Cleanup(func() { loginClientID, loginUser = "", "" })
			t.Setenv("KC_CLIENT_ID", tt.envClient)
			t.Setenv("KC_ADMIN_USER", tt.envUser)

			if got := loginMethod(&tt.stored); got != tt.want {
				t.Errorf("loginMethod() = %q, want %q", got, tt.want)
			}
		})
	}
}
