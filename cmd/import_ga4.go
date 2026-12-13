package hitkeepcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/spf13/afero"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"golang.org/x/oauth2/jwt"

	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
)

const ga4ReadOnlyScope = "https://www.googleapis.com/auth/analytics.readonly"

// This command intentionally bypasses the upload executor and server config.
func newGA4PreviewCommand(fs afero.Fs, base http.RoundTripper) *cobra.Command {
	var q ga4.Query
	var exportDir string
	usageError := func(cmd *cobra.Command, message string) error {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), message)
		return &ExitError{Code: 2}
	}
	command := &cobra.Command{
		Use:   "ga4-preview",
		Short: "Preview historical GA4 web views locally without uploading data",
		Long: `Reconcile 1 to 31 inclusive property-local days ending at least eight days ago.
Set HITKEEP_GA4_CREDENTIALS_FILE to a local Viewer service account JSON file
for a project with the Google Analytics Data API enabled. This read-only
preview consumes Google quota. It never uploads to HitKeep or caches tokens.
Confirm historical time zone settings separately before using daily totals.`,
		Example: "  hitkeep import ga4-preview --property 987654 --stream 123456 --host example.org --time-zone UTC --from 2026-04-01 --to 2026-04-07",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 {
				return usageError(cmd, "GA4 preview takes flags only")
			}
			if err := q.Validate(time.Now()); err != nil {
				return usageError(cmd, err.Error())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			transport, err := ga4Authorization(ctx, fs, base)
			if err != nil {
				return err
			}
			result, err := q.Preview(ctx, transport)
			if err != nil {
				return err
			}
			exported := ""
			if exportDir != "" {
				if err := result.Export(ctx, exportDir); err != nil {
					return err
				}
				exported = " Exported " + ga4.ExportName + "."
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(),
				"GA4 preview %s to %s (%s), %d complete days, %d web views. Daily page_view events and period views agree. No reported quality flags. No HitKeep writes.%s\n",
				q.From, q.To, q.TimeZone, result.Days(), result.Views(), exported)
			if err != nil {
				return errors.New("cannot write GA4 preview summary")
			}
			return nil
		},
	}
	// Refuse repeated source flags instead of silently choosing the last one.
	bind := func(target *string, name, usage string) {
		command.Flags().Func(name, usage, func(value string) error {
			if *target != "" || value == "" {
				return errors.New("provide a single nonempty value")
			}
			*target = value
			return nil
		})
	}
	bind(&q.PropertyID, "property", "Numeric GA4 property `ID`")
	bind(&q.StreamID, "stream", "Numeric web stream `ID`")
	bind(&q.Host, "host", "Exact lowercase `hostname` including any subdomain")
	bind(&q.TimeZone, "time-zone", "Expected IANA property `zone`")
	bind(&q.From, "from", "First date (`YYYY-MM-DD`)")
	bind(&q.To, "to", "Last date (`YYYY-MM-DD`)")
	bind(&exportDir, "export-dir", "Create "+ga4.ExportName+" in an existing private `directory` without overwriting")
	command.SetFlagErrorFunc(func(cmd *cobra.Command, _ error) error {
		return usageError(cmd, "Invalid or repeated GA4 flag. See hitkeep import ga4-preview --help")
	})
	return command
}

type ga4TokenTransport func(*http.Request) (*http.Response, error)

func (f ga4TokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func ga4Authorization(ctx context.Context, fs afero.Fs, base http.RoundTripper) (http.RoundTripper, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	const maxBytes = 64 << 10
	path := os.Getenv("HITKEEP_GA4_CREDENTIALS_FILE")
	if path == "" {
		return nil, errors.New("set HITKEEP_GA4_CREDENTIALS_FILE to a local Viewer service account JSON file")
	}
	info, err := fs.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("expected a local GA4 service account file up to 64 KiB")
	}
	file, err := fs.Open(path)
	if err != nil {
		return nil, errors.New("cannot open local GA4 service account file")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, errors.New("cannot read local GA4 service account file")
	}
	// Accept no endpoint, delegated subject or extra scopes from the file.
	var key struct {
		Type       string `json:"type"`
		Email      string `json:"client_email"`
		PrivateKey string `json:"private_key"`
		KeyID      string `json:"private_key_id"`
	}
	if json.Unmarshal(data, &key) != nil || key.Type != "service_account" || key.Email == "" || key.PrivateKey == "" {
		return nil, errors.New("invalid local GA4 service account file")
	}
	cfg := jwt.Config{
		Email:        key.Email,
		PrivateKey:   []byte(key.PrivateKey),
		PrivateKeyID: key.KeyID,
		Scopes:       []string{ga4ReadOnlyScope},
		TokenURL:     google.JWTTokenURL,
	}
	// x/oauth2/jwt uses PostForm. Bind that exchange to the command context
	// and never forward a signed assertion to a redirect target.
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := &http.Client{
		Transport: ga4TokenTransport(func(req *http.Request) (*http.Response, error) {
			return base.RoundTrip(req.WithContext(ctx))
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	token, err := cfg.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client)).Token()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || !token.Valid() || token.Type() != "Bearer" {
		return nil, errors.New("GA4 authorization failed, check the local service account")
	}
	if scope := token.Extra("scope"); scope != nil && scope != ga4ReadOnlyScope {
		return nil, errors.New("unexpected GA4 authorization scope")
	}
	return &oauth2.Transport{Source: oauth2.StaticTokenSource(token), Base: base}, nil
}
