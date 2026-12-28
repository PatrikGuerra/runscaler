package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/ysya/runscaler/internal/management"
)

func newAPICommand() *cobra.Command {
	api := &cobra.Command{Use: "api", Short: "Administer the optional management API"}
	token := &cobra.Command{Use: "token", Short: "Manage local client credentials"}
	api.AddCommand(token)
	for _, verb := range []string{"create", "list", "rotate", "revoke"} {
		sub := &cobra.Command{Use: verb, Args: cobra.NoArgs}
		var name string
		var ttl time.Duration
		var grants management.Grants
		flags := sub.Flags()
		switch verb {
		case "create":
			flags.StringVar(&name, "name", "", "Client name")
			flags.StringSliceVar(&grants.Actions, "scopes", nil, "Granted operations")
			flags.StringSliceVar(&grants.Groups, "groups", nil, "Visible scale sets (* for all)")
			flags.StringSliceVar(&grants.Fields, "fields", nil, "Granted configuration fields")
		case "rotate", "revoke":
			sub.Use += " NAME"
			sub.Args = cobra.ExactArgs(1)
		}
		if verb == "create" || verb == "rotate" {
			flags.DurationVar(&ttl, "ttl", 90*24*time.Hour, "Credential lifetime")
		}
		sub.RunE = func(cmd *cobra.Command, args []string) (result error) {
			if len(args) == 1 {
				name = args[0]
			}
			if verb != "list" && name == "" {
				return errors.New("--name is required")
			}
			cfg, err := management.LoadHTTPSConfig(os.Getenv("RUNNER_MANAGEMENT_CONFIG"))
			if err != nil {
				return err
			}
			if !cfg.Enabled {
				return errors.New("set RUNNER_MANAGEMENT_CONFIG to an enabled management file")
			}
			ctx := cmd.Context()
			store, err := management.OpenStore(ctx, cfg.Database)
			if err != nil {
				return err
			}
			defer func() {
				if closeErr := store.Close(); closeErr != nil {
					result = errors.Join(result, errors.New("could not close management database"))
				}
			}()
			var secret string
			switch verb {
			case "create":
				if len(grants.Actions) == 0 {
					return errors.New("--scopes is required")
				}
				secret, err = store.Issue(ctx, name, time.Now().Add(ttl), grants)
			case "rotate":
				secret, err = store.Rotate(ctx, name, time.Now().Add(ttl))
			case "revoke":
				return store.Revoke(ctx, name)
			case "list":
				clients, err := store.List(ctx)
				if err != nil {
					return err
				}
				return json.NewEncoder(cmd.OutOrStdout()).Encode(clients)
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), secret)
			return err
		}
		token.AddCommand(sub)
	}
	return api
}
