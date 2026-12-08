// native_signin.go - Interactive user sign-in for the OSIRIS JSON
// Microsoft Azure producer: browser sign-in, the sign-in file and the
// "login" and "logout" subcommands.
//
// Sign-in works like "az login": no application registration is
// needed. Entra ID has no dynamic client registration, so the producer
// signs in with the Microsoft Azure CLI public client application,
// which is pre-authorized for Azure Resource Manager in every tenant
// and is the default client of Microsoft's own Azure SDK developer
// sign-in. Entra ID sign-in logs therefore show "Microsoft Azure CLI".
// An organization with its own public client registration sets
// OSIRIS_AZURE_INTERACTIVE_CLIENT_ID instead. The AZURE_* variables
// belong to service principals and are never read for user sign-in.
//
// The browser flow is the OAuth 2.0 authorization code grant with PKCE
// (RFC 7636) and a loopback redirect on localhost (RFC 8252). The
// refresh token is kept in one sign-in file, readable by the user
// only, so later runs reuse it silently; "logout" deletes it.
//
// Usage:
//
//	osirisjson-producer azure login [--tenant <tenant-id>] [--use-device-code]
//	osirisjson-producer azure logout

package azure

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

// azureCLIClientID is the application ID of the Microsoft Azure CLI
// public client, used for interactive sign-in unless
// OSIRIS_AZURE_INTERACTIVE_CLIENT_ID names another.
const azureCLIClientID = "04b07795-8ddb-461a-bbee-02f9e1bf7b46"

// envInteractiveClient names a public client application to use for
// browser and device code sign-in instead of the Azure CLI client.
const envInteractiveClient = "OSIRIS_AZURE_INTERACTIVE_CLIENT_ID"

// interactiveClientID returns the public client override, or "" for
// the Azure CLI client.
func interactiveClientID() string {
	return strings.TrimSpace(envLookup(envInteractiveClient))
}

// browserSignInTimeout bounds the wait for the browser redirect.
const browserSignInTimeout = 5 * time.Minute

// signIn is the content of the sign-in file.
type signIn struct {
	Tenant       string    `json:"tenant"`
	ClientID     string    `json:"client_id"`
	RefreshToken string    `json:"refresh_token"`
	SavedAt      time.Time `json:"saved_at"`
}

// signInStore keeps one sign-in in a file readable by the user only.
type signInStore struct {
	path string
}

// defaultSignInStore returns the store in the user configuration
// directory (for example ~/.config/osirisjson/azure/signin.json).
func defaultSignInStore() (*signInStore, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locating the user configuration directory: %w", err)
	}
	return &signInStore{path: filepath.Join(dir, "osirisjson", "azure", "signin.json")}, nil
}

// load reads the sign-in. On Unix-like systems a file readable or
// writable by group or others is refused.
func (s *signInStore) load() (signIn, error) {
	info, err := os.Stat(s.path)
	if err != nil {
		return signIn{}, err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return signIn{}, fmt.Errorf("sign-in file %s is accessible by other users (mode %o); run logout and login again", s.path, info.Mode().Perm())
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return signIn{}, err
	}
	var si signIn
	if err := json.Unmarshal(b, &si); err != nil {
		return signIn{}, fmt.Errorf("sign-in file %s: %w", s.path, err)
	}
	return si, nil
}

// save writes the sign-in atomically with mode 0600 in a 0700
// directory.
func (s *signInStore) save(si signIn) error {
	if si.SavedAt.IsZero() {
		si.SavedAt = time.Now().UTC()
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(si)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".signin-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// remove deletes the sign-in; a missing file is not an error.
func (s *signInStore) remove() error {
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// stderrIsTerminal reports whether a user can see a sign-in prompt.
func stderrIsTerminal() bool { return term.IsTerminal(int(os.Stderr.Fd())) }

// openURL is replaced by tests.
var openURL = openBrowser

// openBrowser opens rawURL in the default browser. The URL is passed
// as a single argument, never through a shell.
func openBrowser(rawURL string) error {
	var name string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler"}
	default:
		name = "xdg-open"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	return exec.Command(path, append(args, rawURL)...).Start()
}

func randomURLToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return b64url(b), nil
}

// browserFlow is the authorization code grant with PKCE and a loopback
// redirect. It listens on the IPv4 loopback address and, when
// available, the IPv6 loopback address with the same port, so
// "localhost" works whichever address the browser uses.
func browserFlow(ctx context.Context, entra entraClient, clientID, scope string) (tokenResponse, error) {
	fail := func(err error) (tokenResponse, error) {
		return tokenResponse{}, &AuthError{Method: entra.method, Err: err}
	}
	ln4, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fail(fmt.Errorf("starting the sign-in listener: %w", err))
	}
	port := ln4.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{ln4}
	if ln6, err := net.Listen("tcp", "[::1]:"+strconv.Itoa(port)); err == nil {
		listeners = append(listeners, ln6)
	}
	redirect := "http://localhost:" + strconv.Itoa(port)

	verifier, err := randomURLToken(32)
	if err != nil {
		return fail(err)
	}
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return fail(err)
	}
	state := hex.EncodeToString(stateBytes)
	challenge := sha256.Sum256([]byte(verifier))

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if r.URL.Path != "/" || (q.Get("code") == "" && q.Get("error") == "") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			var res result
			switch {
			case q.Get("state") != state:
				res.err = errors.New("sign-in response state does not match")
			case q.Get("error") != "":
				res.err = &AuthError{Method: entra.method, Code: q.Get("error"), Description: q.Get("error_description")}
			default:
				res.code = q.Get("code")
			}
			msg := "Sign-in complete. You can close this window and return to the terminal."
			if res.err != nil {
				msg = "Sign-in failed: " + res.err.Error()
			}
			io.WriteString(w, "<!doctype html><meta charset=\"utf-8\"><title>OSIRIS JSON producer for Microsoft Azure</title><p>"+html.EscapeString(msg)+"</p>")
			select {
			case done <- res:
			default:
			}
		}),
	}
	for _, ln := range listeners {
		go srv.Serve(ln)
	}
	defer srv.Close()

	authURL := entra.endpoint("authorize") + "?" + url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"response_mode":         {"query"},
		"redirect_uri":          {redirect},
		"scope":                 {scope},
		"state":                 {state},
		"code_challenge":        {b64url(challenge[:])},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}.Encode()
	fmt.Fprintln(os.Stderr, "Opening the browser for Microsoft Entra ID sign-in.")
	if err := openURL(authURL); err != nil {
		fmt.Fprintln(os.Stderr, "Could not open a browser. Open this URL to sign in:")
		fmt.Fprintln(os.Stderr, authURL)
	} else {
		fmt.Fprintln(os.Stderr, "If no browser window appears, open this URL:")
		fmt.Fprintln(os.Stderr, authURL)
	}

	wait, cancel := context.WithTimeout(ctx, browserSignInTimeout)
	defer cancel()
	var res result
	select {
	case res = <-done:
	case <-wait.Done():
		return fail(errors.New("timed out waiting for the browser sign-in"))
	}
	if res.err != nil {
		var ae *AuthError
		if errors.As(res.err, &ae) {
			return tokenResponse{}, ae
		}
		return fail(res.err)
	}
	return entra.post(ctx, "token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {res.code},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
		"scope":         {scope},
	})
}

// subscriptionsAPIVersion is the api-version of the subscription list
// used to confirm a sign-in.
const subscriptionsAPIVersion = "2022-12-01"

// runLogin implements "azure login": it signs the user in, saves the
// sign-in and confirms access by counting the visible subscriptions.
func runLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "Microsoft Entra ID tenant ID or domain (default: the account's home tenant)")
	deviceCode := fs.Bool("use-device-code", false, "sign in with a device code instead of a browser")
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil // the flag set printed its usage
	}
	if err != nil {
		return usageError{err}
	}
	if fs.NArg() > 0 {
		return usagef("login: unexpected argument %q", fs.Arg(0))
	}
	store, err := defaultSignInStore()
	if err != nil {
		return err
	}
	if err := store.remove(); err != nil {
		return err
	}
	method, flow := authBrowser, interactiveFlow(browserFlow)
	if *deviceCode {
		method, flow = authDeviceCode, deviceCodeFlow(func(m string) { fmt.Fprintln(os.Stderr, m) }, time.Second)
	}
	cred := newInteractiveCredential(method, strings.TrimSpace(*tenant), interactiveClientID(), flow, store, func() bool { return true })
	transport, err := newARMTransport(cred, nil)
	if err != nil {
		return err
	}
	subs, _, err := transport.list(context.Background(), "/subscriptions", subscriptionsAPIVersion)
	if err != nil {
		return fmt.Errorf("signed in, but listing subscriptions failed: %w", err)
	}
	where := "home tenant"
	if cred.entra.tenant != "organizations" {
		where = "tenant " + cred.entra.tenant
	}
	if who := signedInAs(context.Background(), cred); who != "" {
		fmt.Fprintf(os.Stderr, "Signed in as %s.\n", who)
	}
	fmt.Fprintf(os.Stderr, "Signed in (%s). %d subscription(s) visible. Sign-in saved to %s\n",
		where, len(subs), store.path)
	return nil
}

// runLogout implements "azure logout".
func runLogout(args []string) error {
	if len(args) > 0 {
		return usagef("logout takes no arguments")
	}
	store, err := defaultSignInStore()
	if err != nil {
		return err
	}
	if err := store.remove(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Signed out: the saved sign-in was removed.")
	return nil
}
