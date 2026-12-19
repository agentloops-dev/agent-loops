package agentsd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/provideroauth"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The carrier's Google discover (#9932, #9935): on a Compute Engine VM, its attached identity
// first; then a Google sign-in (not available in a build with no Google client), a credential
// configuration file and the key.
func TestTheCarrierDiscoversItsAttachedGoogleIdentity(t *testing.T) {
	metadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Metadata-Flavor", "Google")
		switch r.URL.Path {
		case "/computeMetadata/v1/instance/service-accounts/default/email":
			fmt.Fprint(w, "carrier@p.iam.gserviceaccount.com")
		case "/computeMetadata/v1/project/project-id":
			fmt.Fprint(w, "p")
		case "/computeMetadata/v1/instance/service-accounts/default/scopes":
			fmt.Fprint(w, "https://www.googleapis.com/auth/devstorage.read_only\n")
		}
	}))
	t.Cleanup(metadata.Close)
	discover := func(address string) []wire.ProviderConnectMethod {
		c := &carriedProviders{googleMetadata: address, oauth: provideroauth.NewCarrier(nil)}
		out := c.connectGoogle()
		var carried wire.ProviderOAuthCarried
		if out.Error != nil || json.Unmarshal(out.Result, &carried) != nil || carried.Discovered == nil {
			t.Fatalf("%+v", out)
		}
		return carried.Discovered.Methods
	}
	methods := discover(metadata.URL)
	if len(methods) != 4 || methods[0].Method != "attached" || methods[0].Available || deref(methods[0].Account) != "carrier@p.iam.gserviceaccount.com" ||
		deref(methods[0].Project) != "p" || deref(methods[0].Reason) == "" || methods[1].Method != "oauth" ||
		methods[2].Method != "federation" || !methods[2].Available || methods[3].Method != "serviceAccountKey" {
		t.Fatalf("%+v", methods)
	}
	// This test build has no Google client: the sign-in says so.
	if signIn := methods[1]; provideroauth.GoogleClientID == "" && (signIn.Available || !strings.Contains(deref(signIn.Reason), "no Google sign-in")) ||
		len(signIn.Scopes) != 4 {
		t.Fatalf("%+v", signIn)
	}
	metadata.Close()
	if methods := discover(metadata.URL); len(methods) != 3 || methods[0].Method != "oauth" || methods[2].Method != "serviceAccountKey" {
		t.Fatalf("%+v", methods)
	}
}

func TestAGoogleRefusalGetsItsCredentialState(t *testing.T) {
	record := json.RawMessage(`{"id":"g","name":"G","kind":"commands","secretNames":[],"capabilities":[],"contract":1,"rev":1,"commands":{"preset":"gcp-compute-api"}}`)
	words := "compute.googleapis.com answered 403: Compute Engine API has not been used in project 1 before or it is disabled."
	out := wire.ProviderCarried{Error: &words}
	googleCoded(&out, record)
	if out.Code == nil || *out.Code != "api_disabled" {
		t.Fatalf("%+v", out.Code)
	}
	other := wire.ProviderCarried{Error: &words}
	googleCoded(&other, json.RawMessage(`{"commands":{"preset":"digitalocean-api"}}`))
	if other.Code != nil {
		t.Fatal("another preset got a Google state")
	}
}
