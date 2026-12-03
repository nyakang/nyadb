package connectioneditor

import (
	"context"
	"encoding/json"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusNativeEditorURIStorageVaultProbeAndLocalizedForms(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_PUBLIC_IT") != "1" {
		t.Skip("requires owned native Milvus")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Password, CA, ClientCert, ClientKey, Evidence string
		Targets                                       []struct {
			Mode     int
			Endpoint string
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Targets) != 2 {
		t.Fatal("incomplete owned fixture")
	}
	secret := fixture.Password
	defer i18n.SetLocaleFunc(nil)
	for _, target := range fixture.Targets {
		transport := "TLS"
		if target.Mode == 2 {
			transport = "MTLS"
		}
		t.Run(transport, func(t *testing.T) {
			i18n.SetLocaleFunc(nil)
			endpoint := target.Endpoint
			options := url.Values{"sslmode": {"verify-full"}, "ca_file": {fixture.CA}, "server_name": {"milvus.fixture"}}
			if target.Mode == 2 {
				options.Set("client_cert_file", fixture.ClientCert)
				options.Set("client_key_file", fixture.ClientKey)
			}
			u, err := url.Parse(endpoint)
			if err != nil || u.Host == "" || secret == "" {
				t.Fatal("incomplete native fixture")
			}
			u.Scheme, u.User, u.Path, u.RawQuery = "milvus", url.UserPassword("root", secret), "/default", options.Encode()
			path := filepath.Join(t.TempDir(), "config.sqlite")
			db, err := localdb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { db.Close() }()
			service := connections.NewService(localdb.NewProfileStore(db))
			vault := &memoryCredentialVault{secrets: map[string]string{}}
			var closed atomic.Int32
			probe := func(ctx context.Context, p connections.Profile, secret string) error {
				cfg, err := connections.MilvusProfileConfig(p)
				if err != nil {
					return err
				}
				client, err := milvus.Open(ctx, cfg, secret)
				if err != nil {
					return err
				}
				client.Close()
				closed.Add(1)
				return nil
			}
			s := New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
			if err = s.ImportURI(u.String()); err != nil {
				t.Fatal("public URI import failed", err)
			}
			s.connectionSavePassword = true
			s.Save()
			profiles, err := service.List(context.Background())
			if err != nil || len(profiles) != 1 || s.Error() != "" {
				t.Fatal("native editor save failed", s.Error(), err)
			}
			p := profiles[0]
			public, _ := json.Marshal(p)
			if strings.Contains(string(public), secret) {
				t.Fatal("native token entered profile")
			}
			s.Close()
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = localdb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			service = connections.NewService(localdb.NewProfileStore(db))
			reopened, err := service.Get(context.Background(), p.ID)
			if err != nil || reopened.MilvusOptions != p.MilvusOptions || reopened.Username != p.Username || reopened.Database != p.Database {
				t.Fatal("restart lost original scope", err)
			}
			s = New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
			defer s.Close()
			s.OpenProfile(reopened)
			if s.connectionSecret != secret || !s.connectionSavePassword {
				t.Fatal("restart lost separate native token")
			}
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
			if err = tt.Click("测试连接"); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(30 * time.Second)
			for s.connectionTesting && time.Now().Before(deadline) {
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
			if s.connectionTesting || s.Error() != "" || closed.Load() != 1 {
				t.Fatal("original native probe did not close", s.Error())
			}
			s.connectionSecret = "incorrect-native-password"
			tt.Frame()
			if err = tt.Click("测试连接"); err != nil {
				t.Fatal(err)
			}
			deadline = time.Now().Add(30 * time.Second)
			for s.connectionTesting && time.Now().Before(deadline) {
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
			if s.connectionTesting || s.Error() == "" {
				t.Fatal("wrong native principal credential was accepted")
			}
			stillSaved, err := service.Get(t.Context(), p.ID)
			if err != nil || stillSaved.Username != "root" || stillSaved.MilvusOptions != p.MilvusOptions {
				t.Fatal("failed probe changed original profile")
			}
			// Capture masked illustrative input, never the real fixture credential.
			s.connectionSecret = "example-masked-token"
			for _, language := range []string{"zh-Hans", "en"} {
				i18n.SetLocaleFunc(func() string { return language })
				s.connectionSecret = secret
				tt.Frame()
				if err = tt.Click(locales.Text("测试连接")); err != nil {
					t.Fatal(err)
				}
				deadline = time.Now().Add(30 * time.Second)
				for s.connectionTesting && time.Now().Before(deadline) {
					tt.Frame()
					time.Sleep(5 * time.Millisecond)
				}
				if s.connectionTesting || s.Error() != "" {
					t.Fatal("localized native probe failed", s.Error())
				}
				s.connectionSecret = "example-masked-token"
				for _, tab := range []string{"常规", "高级", "SSL"} {
					tt.Frame()
					if err = tt.Click(locales.Text(tab)); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if tt.HasText("example-masked-token") {
						t.Fatal("token visible in native form")
					}
					for _, name := range []string{"保存连接", "取消连接向导"} {
						assertQdrantControlVisible(t, tt, name, [2]int{900, 700})
					}
					if tab == "常规" {
						for _, name := range []string{"Milvus 数据库", "Milvus 认证方式", "Milvus 用户名", "Milvus 密码"} {
							assertQdrantControlVisible(t, tt, name, [2]int{900, 700})
						}
					}
					file, err := os.Create(filepath.Join(fixture.Evidence, "native174-editor-"+transport+"-"+language+"-"+tab+".png"))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(file, tt.Image())
					closeErr := file.Close()
					if err != nil || closeErr != nil {
						t.Fatal("form evidence failed")
					}
				}
			}
			i18n.SetLocaleFunc(nil)
			for _, action := range []string{"replace", "close", "anonymous"} {
				testMilvusNativeLateEditorResult(t, reopened, secret, action)
			}
			evidence, err := json.MarshalIndent(map[string]any{"transport": transport, "profile": reopened, "successful_probes_closed": closed.Load(), "late_native_results_discarded": []string{"replace", "close", "anonymous"}, "wrong_credential_rejected": true, "persisted_native_identity": reopened.Kind == connections.Milvus && reopened.Username == "root" && reopened.Database == "default", "password_absent_from_profile": true}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(fixture.Evidence, "native174-editor-"+transport+".json"), evidence, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Hold a successfully completed real native probe at the callback boundary.
// Replacing the UI must revoke its captured result even if the driver succeeded
// immediately before cancellation and returns success after the replacement.
func testMilvusNativeLateEditorResult(t *testing.T, profile connections.Profile, secret, action string) {
	t.Helper()
	observed := make(chan error, 1)
	released := make(chan struct{})
	canceled := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(released) }) }
	defer release()
	s := New(Dependencies{TestConnection: func(ctx context.Context, captured connections.Profile, password string) error {
		cfg, err := connections.MilvusProfileConfig(captured)
		if err == nil {
			var client *milvus.Client
			client, err = milvus.Open(ctx, cfg, password)
			if client != nil {
				client.Close()
			}
		}
		observed <- err
		<-ctx.Done()
		close(canceled)
		<-released
		return err
	}})
	defer s.Close()
	s.OpenProfile(profile)
	s.connectionSecret = secret
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
	if err := tt.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	original := s.connectionTestResults
	select {
	case err := <-observed:
		if err != nil {
			t.Fatal("original native probe failed before held callback", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("native probe did not reach callback boundary")
	}
	switch action {
	case "replace":
		if err := s.OpenNew(connections.Milvus, ""); err != nil {
			t.Fatal(err)
		}
		s.connectionDraft.Name = "replacement native draft"
	case "close":
		s.Close()
	case "anonymous":
		s.setMilvusAuth("none")
	default:
		t.Fatal("unknown transition")
	}
	generation, message, draft := s.connectionTestGeneration, s.connectionTestMessage, s.connectionDraft
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("original probe context was not revoked")
	}
	release()
	select {
	case result := <-original:
		if result.err != nil || result.generation == generation {
			t.Fatal("invalid held native result")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("original probe callback did not finish")
	}
	tt.Frame()
	if s.Testing() || s.connectionTestResults != nil || s.Error() != "" || s.connectionSecret != "" || s.connectionTestGeneration != generation || s.connectionTestMessage != message || s.connectionDraft.Name != draft.Name || s.connectionDraft.MilvusOptions != draft.MilvusOptions {
		t.Fatalf("late native callback changed %s draft", action)
	}
}
