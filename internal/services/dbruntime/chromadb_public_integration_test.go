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
	"github.com/nyakang/nyadb/internal/services/chromadb"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestChromaNativeBuiltinPublicProfileTLSAndGeneration(t *testing.T) {
	if os.Getenv("NYADB_CHROMA_IT") != "1" {
		t.Skip("requires owned native ChromaDB")
	}
	ctx := context.Background()
	secret := os.Getenv("NYADB_CHROMA_TOKEN")
	for _, transport := range []string{"HTTP", "TLS", "MTLS"} {
		t.Run(transport, func(t *testing.T) {
			endpoint := os.Getenv("NYADB_CHROMA_ENDPOINT")
			options := url.Values{"auth": {"token"}, "sslmode": {"disable"}}
			if transport != "HTTP" {
				endpoint = os.Getenv("NYADB_CHROMA_" + transport + "_ENDPOINT")
				options.Set("sslmode", "verify-full")
				options.Set("ca_file", os.Getenv("NYADB_CHROMA_TLS_CA"))
				options.Set("server_name", "native128.local")
			}
			if transport == "MTLS" {
				options.Set("client_cert_file", os.Getenv("NYADB_CHROMA_TLS_CLIENT_CERT"))
				options.Set("client_key_file", os.Getenv("NYADB_CHROMA_TLS_CLIENT_KEY"))
			}
			u, err := url.Parse(endpoint)
			if err != nil || u.Host == "" || secret == "" {
				t.Fatal("incomplete native fixture")
			}
			u.Scheme, u.User, u.Path, u.RawQuery = "chromadb", url.UserPassword("default_tenant", secret), "/default_database", options.Encode()
			parsed, err := connections.ParseURI(u.String())
			if err != nil {
				t.Fatal("public URI failed", err)
			}
			p := parsed.Profile
			p.ID = 12901
			m := New()
			RegisterBuiltins(m, nil)
			defer m.Close()
			if err = m.Test(ctx, p, parsed.Password); err != nil || m.IsConnected(p.ID) {
				t.Fatal("probe published session or failed", err)
			}
			if os.Getenv("NYADB_CHROMA_AUTH_ENFORCED") == "1" {
				if err = m.Test(ctx, p, "wrong-native-token"); err == nil {
					t.Fatal("public provider bypassed native authentication")
				}
			}
			if os.Getenv("NYADB_CHROMA_AUTH_ENFORCED") == "0" {
				anonymous := p
				anonymous.ChromaOptions.Auth = "none"
				if err = m.Test(ctx, anonymous, ""); err != nil {
					t.Fatal("anonymous native mode failed", err)
				}
			}
			session, err := m.ConnectSession(ctx, p, parsed.Password)
			if err != nil {
				t.Fatal(err)
			}
			n := contract.NamespaceRef{ProfileID: p.ID, Catalog: "default_tenant", Schema: "default_database"}
			if m.Namespace(p.ID, p.Database) != n {
				t.Fatal("public namespace lost original identity")
			}
			cfg, _ := connections.ChromaProfileConfig(p)
			admin, err := chromadb.Open(ctx, cfg, parsed.Password)
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close()
			name := "native129-runtime-" + strings.ToLower(transport)
			prefix := "/api/v2/tenants/default_tenant/databases/default_database/collections"
			if _, err = admin.Do(ctx, chromadb.Request{Method: "POST", Path: prefix, Body: []byte(`{"name":"` + name + `"}`)}); err != nil {
				t.Fatal(err)
			}
			collection, _, err := admin.Collection(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			object := n.Object("collection", collection.ID)
			provider, err := contract.Require[contract.QueryProvider](session)
			if err != nil {
				t.Fatal(err)
			}
			lease, err := provider.ReserveQuery(12901)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release()
			source := "POST " + prefix + "/" + collection.ID + "/add\n" + `{"ids":["public-original"],"embeddings":[[1,0]],"documents":["public original 中文"],"metadatas":[{"big":9007199254740993}]}`
			if _, err = lease.Execute(ctx, p.Database, source); err != nil {
				t.Fatal("public native write failed", err)
			}
			data, err := contract.ComposeData(session).ReserveDocument(object)
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			runtime := data.Runtime()
			page, err := runtime.AdvancedLoader(ctx, p.ID, p.Database, collection.ID, contract.DataOptions{Object: object, Limit: 10})
			if err != nil || len(page.Rows) != 1 || page.Rows[0][1].Text != "public original 中文" || !strings.Contains(page.Rows[0][2].Text, "9007199254740993") {
				t.Fatal("public grid changed original values", err)
			}
			if runtime.Saver != nil || runtime.Importer != nil {
				t.Fatal("unaccepted write grid exposed")
			}
			if _, err = contract.ComposeData(session).ReserveDocument(n.Object("collection", name)); err == nil {
				t.Fatal("display label accepted as UUID")
			}
			generation := session.Generation()
			if err = m.Disconnect(p.ID); err != nil {
				t.Fatal(err)
			}
			next, err := m.ConnectSession(ctx, p, parsed.Password)
			if err != nil || next.Generation() <= generation {
				t.Fatal("original public generation not revoked", err)
			}
			if _, err = runtime.AdvancedLoader(ctx, p.ID, p.Database, collection.ID, contract.DataOptions{Object: object, Limit: 10}); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("closed original data lease accepted read", err)
			}
			body, _ := json.Marshal(map[string]any{"object": object, "public_profile": true, "probe_did_not_publish": true, "transport": transport, "generation_advanced": true})
			if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_CHROMA_EVIDENCE"), "native129-runtime-"+strings.ToLower(transport)+".json"), body, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
