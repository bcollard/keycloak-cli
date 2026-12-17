package cmd

import (
	"fmt"
	"os"

	"github.com/bcollard/keycloak-cli/internal/api"
	"github.com/bcollard/keycloak-cli/internal/config"
	"github.com/bcollard/keycloak-cli/internal/tui"
	"github.com/spf13/cobra"
)

var (
	loginServer           string
	loginUser             string
	loginClientID         string
	loginSecretHeaderName string
)

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with Keycloak and save credentials",
	Long: `Authenticate with Keycloak and save credentials.

kc signs in either as an admin user with a password (ROPC), or as a
confidential client with its secret (client-credentials grant), which
does not prompt for OTP.

The method is chosen in this order:
  1. --client-id or KC_CLIENT_ID: client credentials.
  2. --user or KC_ADMIN_USER: password.
  3. The method of the last successful kc login.
  4. Client credentials if the config has a client-id and no username,
     otherwise password.

For client credentials, the secret comes from KC_CLIENT_SECRET, the
saved config, or a hidden prompt.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Load stored config as lowest-priority fallback
		stored, _ := config.LoadConfig()
		if stored == nil {
			stored = &config.Config{}
		}

		serverURL := loginServer
		if serverURL == "" {
			serverURL = os.Getenv("KC_SERVER")
		}
		if serverURL == "" {
			serverURL = stored.ServerURL
		}
		if serverURL == "" {
			var err error
			serverURL, err = tui.Input("Server URL", "https://keycloak.example.com", true)
			if err != nil {
				return err
			}
		}

		if loginMethod(stored) == config.GrantClientCredentials {
			return loginWithClient(serverURL, stored)
		}
		return loginWithPassword(serverURL, stored)
	},
}

// loginMethod picks the grant type for kc login. See loginCmd.Long.
func loginMethod(stored *config.Config) string {
	switch {
	case loginClientID != "" || os.Getenv("KC_CLIENT_ID") != "":
		return config.GrantClientCredentials
	case loginUser != "" || os.Getenv("KC_ADMIN_USER") != "":
		return config.GrantPassword
	case stored.LoginMethod != "":
		return stored.LoginMethod
	case stored.ClientID != "" && stored.Username == "":
		return config.GrantClientCredentials
	default:
		return config.GrantPassword
	}
}

func loginWithClient(serverURL string, stored *config.Config) error {
	clientID := loginClientID
	if clientID == "" {
		clientID = os.Getenv("KC_CLIENT_ID")
	}
	if clientID == "" {
		clientID = stored.ClientID
	}
	if clientID == "" {
		var err error
		clientID, err = tui.Input("Client ID", "kc-cli", true)
		if err != nil {
			return err
		}
	}

	clientSecret := os.Getenv("KC_CLIENT_SECRET")
	// The saved secret belongs to the saved client; don't send it for another one.
	if clientSecret == "" && clientID == stored.ClientID {
		clientSecret = stored.ClientSecret
	}
	if clientSecret == "" {
		var err error
		clientSecret, err = tui.Password("Client secret")
		if err != nil {
			return err
		}
	}

	headerName, headerValue, err := secretHeader(stored)
	if err != nil {
		return err
	}
	if err := api.LoginClient(serverURL, clientID, clientSecret, headerName, headerValue); err != nil {
		return err
	}
	fmt.Println("Logged in successfully (client credentials).")
	return nil
}

func loginWithPassword(serverURL string, stored *config.Config) error {
	username := loginUser
	if username == "" {
		username = os.Getenv("KC_ADMIN_USER")
	}
	if username == "" {
		username = stored.Username
	}
	if username == "" {
		var err error
		username, err = tui.Input("Admin username", "admin", true)
		if err != nil {
			return err
		}
	}

	password := os.Getenv("KC_ADMIN_PASSWORD")
	if password == "" {
		password = stored.Password
	}
	if password == "" {
		var err error
		password, err = tui.Password("Admin password")
		if err != nil {
			return err
		}
	}

	headerName, headerValue, err := secretHeader(stored)
	if err != nil {
		return err
	}
	if err := api.Login(serverURL, username, password, headerName, headerValue); err != nil {
		return err
	}
	fmt.Println("Logged in successfully.")
	return nil
}

// secretHeader resolves the optional extra header sent on admin requests.
func secretHeader(stored *config.Config) (name, value string, err error) {
	name = loginSecretHeaderName
	if name == "" {
		name = os.Getenv("KC_ADMIN_SECRET_HEADER_NAME")
	}
	if name == "" {
		name = stored.AdminSecretHeaderName
	}
	if name == "" {
		return "", "", nil
	}
	value = os.Getenv("KC_ADMIN_SECRET_HEADER_VALUE")
	if value == "" {
		value = stored.AdminSecretHeaderValue
	}
	if value == "" {
		value, err = tui.Password(fmt.Sprintf("Value for header '%s'", name))
	}
	return name, value, err
}

func init() {
	loginCmd.Flags().StringVarP(&loginServer, "server", "s", "", "Keycloak server URL (overrides KC_SERVER env var)")
	loginCmd.Flags().StringVarP(&loginUser, "user", "u", "", "Admin username; selects password login (overrides KC_ADMIN_USER env var)")
	loginCmd.Flags().StringVar(&loginClientID, "client-id", "", "Client ID; selects client-credentials login (overrides KC_CLIENT_ID env var)")
	loginCmd.Flags().StringVar(&loginSecretHeaderName, "secret-header-name", "", "Extra header name forwarded on every admin request (overrides KC_ADMIN_SECRET_HEADER_NAME env var)")
	rootCmd.AddCommand(loginCmd)
}
