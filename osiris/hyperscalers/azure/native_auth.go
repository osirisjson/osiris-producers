// native_auth.go - Explicit Microsoft Entra ID credential selection for
// the OSIRIS JSON Microsoft Azure producer native (Azure SDK for Go)
// acquisition path.
//
// The producer never walks an implicit credential chain: the operator
// names exactly one authentication method and only that method is
// tried, so a run cannot silently authenticate as an unexpected
// identity (for example a developer CLI session on a build host).
// No credential chain and no Azure CLI session is ever used. The flows
// themselves are in native_entra.go.
//
// Supported methods and their inputs (standard azidentity environment
// variables; secrets are never accepted on the command line):
//
//	browser             interactive browser sign-in, the default;
//	                    optional OSIRIS_AZURE_INTERACTIVE_CLIENT_ID
//	device-code         device code sign-in printed to stderr; same
//	                    optional input as browser
//	client-secret       AZURE_TENANT_ID, AZURE_CLIENT_ID,
//	                    AZURE_CLIENT_SECRET
//	client-certificate  AZURE_TENANT_ID, AZURE_CLIENT_ID,
//	                    AZURE_CLIENT_CERTIFICATE_PATH (unencrypted PEM
//	                    holding the certificate and its RSA key)
//	managed-identity    optional AZURE_CLIENT_ID for a user-assigned
//	                    identity; App Service IDENTITY_ENDPOINT and
//	                    IDENTITY_HEADER when present, else IMDS
//	workload-identity   AZURE_TENANT_ID, AZURE_CLIENT_ID,
//	                    AZURE_FEDERATED_TOKEN_FILE
//
// Browser and device code sign-in need no application registration and
// are saved by "azure login" (see native_signin.go). They never read
// the AZURE_* service principal variables, so a principal left in the
// environment cannot replace the user's own sign-in, the tenant comes
// from "azure login --tenant" or the saved sign-in. Service principal
// and managed identity tokens are held in memory only.

package azure

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
)

// Authentication method names accepted by [newNativeCredential].
const (
	authBrowser           = "browser"
	authDeviceCode        = "device-code"
	authClientSecret      = "client-secret"
	authClientCertificate = "client-certificate"
	authManagedIdentity   = "managed-identity"
	authWorkloadIdentity  = "workload-identity"
)

// authMethods lists the accepted methods in help order.
var authMethods = []string{
	authBrowser, authDeviceCode, authClientSecret,
	authClientCertificate, authManagedIdentity, authWorkloadIdentity,
}

// envLookup returns an environment variable; tests replace it.
var envLookup = os.Getenv

// newNativeCredential builds the single credential named by method;
// an empty method is browser sign-in. It returns an error when the
// method is unknown or a required input is missing; it never falls
// back to another method.
func newNativeCredential(method string) (azcore.TokenCredential, error) {
	tenant := strings.TrimSpace(envLookup("AZURE_TENANT_ID"))
	clientID := strings.TrimSpace(envLookup("AZURE_CLIENT_ID"))

	switch m := strings.ToLower(strings.TrimSpace(method)); m {
	case "", authBrowser, authDeviceCode:
		store, err := defaultSignInStore()
		if err != nil {
			return nil, err
		}
		flow, name := interactiveFlow(browserFlow), authBrowser
		if m == authDeviceCode {
			flow, name = deviceCodeFlow(func(msg string) { fmt.Fprintln(os.Stderr, msg) }, time.Second), authDeviceCode
		}
		return newInteractiveCredential(name, "", interactiveClientID(), flow, store, stderrIsTerminal), nil
	case authClientSecret:
		secret := envLookup("AZURE_CLIENT_SECRET")
		if err := requireInputs(m, []input{{"AZURE_TENANT_ID", tenant}, {"AZURE_CLIENT_ID", clientID},
			{"AZURE_CLIENT_SECRET", secret}}); err != nil {
			return nil, err
		}
		return newClientSecretCredential(tenant, clientID, secret), nil
	case authClientCertificate:
		path := strings.TrimSpace(envLookup("AZURE_CLIENT_CERTIFICATE_PATH"))
		if err := requireInputs(m, []input{{"AZURE_TENANT_ID", tenant}, {"AZURE_CLIENT_ID", clientID},
			{"AZURE_CLIENT_CERTIFICATE_PATH", path}}); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading client certificate: %w", err)
		}
		return newClientCertificateCredential(tenant, clientID, data)
	case authManagedIdentity:
		return newManagedIdentityCredential(clientID), nil
	case authWorkloadIdentity:
		file := strings.TrimSpace(envLookup("AZURE_FEDERATED_TOKEN_FILE"))
		if err := requireInputs(m, []input{{"AZURE_TENANT_ID", tenant}, {"AZURE_CLIENT_ID", clientID},
			{"AZURE_FEDERATED_TOKEN_FILE", file}}); err != nil {
			return nil, err
		}
		return newWorkloadIdentityCredential(tenant, clientID, file), nil
	default:
		return nil, fmt.Errorf("unknown authentication method %q (one of: %s)", method, strings.Join(authMethods, ", "))
	}
}

// input is a named required authentication input.
type input struct{ name, value string }

// requireInputs reports every missing required input of method by
// name, never by value.
func requireInputs(method string, inputs []input) error {
	var missing []string
	for _, in := range inputs {
		if in.value == "" {
			missing = append(missing, in.name)
		}
	}
	if len(missing) > 0 {
		return errors.New("authentication method " + method + " requires " + strings.Join(missing, ", "))
	}
	return nil
}
