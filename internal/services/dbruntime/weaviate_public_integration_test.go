package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestWeaviateNativeBuiltinPublicProfileTLSAndGeneration(t *testing.T) {
	if os.Getenv("NYADB_WEAVIATE_IT") != "1" {
		t.Skip("requires owned native Weaviate")
	}
	ctx := context.Background()
	secret := os.Getenv("NYADB_WEAVIATE_TOKEN")
	for _, transport := range []string{"HTTP", "TLS", "MTLS", "ANONYMOUS"} {
		t.Run(transport, func(t *testing.T) {
			endpoint := os.Getenv("NYADB_WEAVIATE_ENDPOINT")
			options := url.Values{"auth": {"token"}, "sslmode": {"disable"}}
			credential := secret
			if transport == "ANONYMOUS" {
				endpoint = os.Getenv("NYADB_WEAVIATE_ANONYMOUS_ENDPOINT")
				options.Set("auth", "none")
				credential = ""
			} else if transport != "HTTP" {
				endpoint = os.Getenv("NYADB_WEAVIATE_" + transport + "_ENDPOINT")
				options.Set("sslmode", "verify-full")
				options.Set("ca_file", os.Getenv("NYADB_WEAVIATE_TLS_CA"))
				options.Set("server_name", "native133.local")
			}
			if transport == "MTLS" {
				options.Set("client_cert_file", os.Getenv("NYADB_WEAVIATE_TLS_CLIENT_CERT"))
				options.Set("client_key_file", os.Getenv("NYADB_WEAVIATE_TLS_CLIENT_KEY"))
			}
			u, err := url.Parse(endpoint)
			if err != nil || u.Host == "" || secret == "" {
				t.Fatal("incomplete native fixture")
			}
			if credential != "" {
				options.Set("token", credential)
			}
			u.Scheme, u.RawQuery = "weaviate", options.Encode()
			parsed, err := connections.ParseURI(u.String())
			if err != nil {
				t.Fatal("public URI", err)
			}
			p := parsed.Profile
			p.ID = 13701
			m := New()
			RegisterBuiltins(m, nil)
			defer m.Close()
			if err = m.Test(ctx, p, parsed.Password); err != nil || m.IsConnected(p.ID) {
				t.Fatal("probe published session or failed", err)
			}
			if transport != "ANONYMOUS" {
				if err = m.Test(ctx, p, "wrong-native-token"); err == nil || m.IsConnected(p.ID) {
					t.Fatal("bad token accepted or published")
				}
			}
			session, err := m.ConnectSession(ctx, p, parsed.Password)
			if err != nil {
				t.Fatal(err)
			}
			n := contract.NamespaceRef{ProfileID: p.ID}
			if m.Namespace(p.ID, "Weaviate") != n || m.Namespace(p.ID, "") != n || m.Namespace(p.ID, "invented").ProfileID != 0 {
				t.Fatal("public namespace replaced empty native identity")
			}
			provider, err := contract.Require[contract.QueryProvider](session)
			if err != nil {
				t.Fatal(err)
			}
			lease, err := provider.ReserveQuery(13701)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release()
			name := "Public137" + transport
			schema := `POST /v1/schema
{"class":"` + name + `","vectorizer":"none","properties":[{"name":"text","dataType":["text"]},{"name":"exact","dataType":["int"]}]}`
			if _, err = lease.Execute(ctx, "Weaviate", schema); err != nil {
				t.Fatal("native schema", err)
			}
			request := `POST /v1/objects
{"class":"` + name + `","id":"00000000-0000-4000-8000-000000001373","vector":[1,0],"properties":{"text":"public original 中文","exact":9007199254740993}}`
			if _, err = lease.Execute(ctx, "Weaviate", request); err != nil {
				t.Fatal("public native write", err)
			}
			object := n.Object("collection", name)
			data, err := contract.ComposeData(session).ReserveDocument(object)
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			runtime := data.Runtime()
			page, err := runtime.AdvancedLoader(ctx, p.ID, "Weaviate", name, contract.DataOptions{Object: object, Limit: 10})
			if err != nil || len(page.Rows) != 1 || !strings.Contains(page.Rows[0][2].Text, "public original 中文") || !strings.Contains(page.Rows[0][2].Text, "9007199254740992") {
				t.Fatal("native grid lost original returned values", err)
			}
			if runtime.Saver != nil || runtime.Importer != nil {
				t.Fatal("unaccepted grid mutation exposed")
			}
			metadata, err := contract.Require[contract.MetadataProvider](session)
			if err != nil {
				t.Fatal(err)
			}
			structure, err := metadata.TableMetadata(ctx, object)
			if err != nil || structure.Object != object || structure.Incarnation != "" {
				t.Fatal("native class metadata claimed an incarnation", err)
			}
			generation := session.Generation()
			if err = m.Disconnect(p.ID); err != nil {
				t.Fatal(err)
			}
			next, err := m.ConnectSession(ctx, p, parsed.Password)
			if err != nil || next.Generation() <= generation {
				t.Fatal("original generation not revoked", err)
			}
			if _, err = runtime.AdvancedLoader(ctx, p.ID, "Weaviate", name, contract.DataOptions{Object: object, Limit: 10}); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("retired original lease accepted read", err)
			}
			body, _ := json.Marshal(map[string]any{"object": object, "public_profile": true, "probe_did_not_publish": true, "transport": transport, "generation_advanced": true, "empty_native_namespace_preserved": true, "native_numeric_rounding_preserved": true, "no_incarnation_claim": true})
			if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "native137-runtime-"+strings.ToLower(transport)+".json"), body, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
