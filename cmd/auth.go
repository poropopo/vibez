package cmd

import (
	"fmt"

	"github.com/simone-vibes/vibez/internal/auth"
	"github.com/simone-vibes/vibez/internal/config"
	"github.com/spf13/cobra"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Manage authentication",
}

var authLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Log in to your music provider",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(cfgFile)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}
		auth.ApplyEmbedded(cfg)
		if auth.ClientTokenMode(cfg) || cfg.AppleDeveloperToken == "" {
			return auth.LoginClient(cfg)
		}
		return auth.Login(cfg)
	},
}

var authLogoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Log out and clear saved tokens",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(cfgFile)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}
		return auth.Logout(cfg)
	},
}

var authStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show authentication status",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(cfgFile)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}
		if !auth.HasUserToken(cfg) {
			fmt.Println("Not authenticated.")
			return nil
		}
		sf := cfg.StoreFront
		if sf == "" {
			sf = "auto-detected"
		}
		if auth.ClientTokenMode(cfg) {
			fmt.Printf("Authenticated with Apple Music web client token (storefront: %s)\n", sf)
		} else {
			fmt.Printf("Authenticated with Apple Music (storefront: %s)\n", sf)
		}
		return nil
	},
}

func init() {
	authCmd.AddCommand(authLoginCmd)
	authCmd.AddCommand(authLogoutCmd)
	authCmd.AddCommand(authStatusCmd)
	rootCmd.AddCommand(authCmd)
}
