// tty.go - Interactive credential prompts for the HPE Aruba Networking
// Central OSIRIS JSON producer.
//
// When neither --token-file nor the credential environment variables
// supply anything, the producer asks on the controlling terminal
// (/dev/tty), so secrets never need to be passed as CLI flags (visible
// in `ps` and shell history). Secret values are read with echo
// disabled, live only in memory for the run and are never written to
// disk.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

// openTTY opens the controlling terminal for interactive prompts.
// Returns an error when none is available (e.g. running under cron/CI
// with no tty) so callers fail with a clear message instead of hanging.
func openTTY() (*os.File, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("no interactive terminal available")
	}
	return tty, nil
}

// promptVisible prompts for a non-secret value (e.g. client_id) via
// /dev/tty with normal echo, returning the trimmed input.
func promptVisible(prompt string) (string, error) {
	tty, err := openTTY()
	if err != nil {
		return "", err
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("reading input: %w", err)
	}
	return strings.TrimSpace(line), nil
}

// promptHidden prompts for a secret value via /dev/tty with echo
// disabled.
func promptHidden(prompt string) (string, error) {
	tty, err := openTTY()
	if err != nil {
		return "", err
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	value, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(tty)
	if err != nil {
		return "", fmt.Errorf("reading input: %w", err)
	}
	return strings.TrimSpace(string(value)), nil
}

// promptAuth asks for credentials on the terminal. With a client ID it
// asks for the client secret (central or glp mode) without one it
// asks for an access token (token mode). The mode and workspace ID
// already resolved from flags or environment are kept.
func promptAuth(s authSettings, askVisible, askHidden func(string) (string, error)) (authSettings, error) {
	id, err := askVisible("HPE GreenLake personal API client ID (Enter to use an access token instead): ")
	if err != nil {
		return s, fmt.Errorf("no credentials supplied and %w; use --token-file or the ARUBA_CENTRAL_* environment variables", err)
	}
	if id != "" {
		secret, err := askHidden("Client secret: ")
		if err != nil {
			return s, err
		}
		if secret == "" {
			return s, fmt.Errorf("a client secret is required")
		}
		s.ClientID, s.ClientSecret = id, secret
		return s, nil
	}
	token, err := askHidden("New Central access token: ")
	if err != nil {
		return s, err
	}
	if token == "" {
		return s, fmt.Errorf("an access token or client credentials are required")
	}
	s.AccessToken = token
	return s, nil
}
