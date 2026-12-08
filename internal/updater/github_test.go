package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"runtime"
	"strings"
	"testing"
)

func TestCheckReleaseChannels(t *testing.T) {
	t.Setenv("BOTORA_UPDATE_MANIFEST_URL", "")
	t.Setenv("BOTORA_UPDATE_GITHUB_TOKEN", "")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	exeName := "botora"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	archive := buildTestZipArchive(t, exeName, []byte("updated binary"))
	checksum := sha256.Sum256(archive)
	const finalTag = "v2.0.0+release-build.01"
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unauthenticated discovery or download sent Authorization")
		}
		release := func(tag string) githubRelease {
			assetsURL := base + "/assets/" + tag + "/"
			return githubRelease{TagName: tag, Assets: []githubReleaseAsset{
				{Name: "manifest.json", DownloadURL: assetsURL + "manifest.json"},
				{Name: "manifest.json.sig", DownloadURL: assetsURL + "manifest.json.sig"},
			}}
		}
		if strings.HasSuffix(r.URL.Path, "/repos/"+DefaultRepo+"/releases") {
			var releases []githubRelease
			switch r.URL.Query().Get("page") {
			case "1":
				draft := release("v8.0.0")
				draft.Draft = true
				unsigned := release("v7.0.0")
				unsigned.Assets = unsigned.Assets[:1]
				releases = []githubRelease{draft, unsigned, release("v6.0.0-beta.01"), release("channel-beta"), release("v2.0.0-beta.2")}
				w.Header().Set("Link", "<"+base+r.URL.Path+"?per_page=30&page=2>; rel=\"next\"")
			case "2":
				releases = []githubRelease{release("v2.0.0-beta.10"), release("v2.0.0-beta.11"), release("v2.0.0-beta.12")}
				if !strings.HasPrefix(r.URL.Path, "/prereleases-only/") {
					markedPrerelease := release("v1.99.0")
					markedPrerelease.Prerelease = true
					releases = append(releases, release("v1.9.0"), markedPrerelease)
				}
				if strings.HasPrefix(r.URL.Path, "/final/") {
					releases = append(releases, release(finalTag), release("v1.8.0"))
				}
			default:
				t.Errorf("unexpected release page: %s", r.URL.RawQuery)
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(releases)
			return
		}

		file, tag := path.Base(r.URL.Path), path.Base(path.Dir(r.URL.Path))
		switch tag {
		case "v2.0.0-beta.2", "v2.0.0-beta.10", "v2.0.0-beta.11", "v2.0.0-beta.12", "v1.8.0", "v1.9.0", "v1.99.0", finalTag:
		default:
			t.Errorf("requested an ineligible release: %s", tag)
			http.NotFound(w, r)
			return
		}
		assetKey := runtime.GOOS + "-" + runtime.GOARCH + "-archive"
		if tag == "v2.0.0-beta.11" {
			assetKey = "other-platform-archive"
		}
		manifest := Manifest{
			Version:       strings.TrimPrefix(tag, "v"),
			Channel:       DefaultChannel(tag),
			SchemaVersion: 30,
			Assets: map[string]Asset{assetKey: {
				Name: "botora.zip", URL: base + "/assets/" + tag + "/botora.zip",
				Size: int64(len(archive)), SHA256: hex.EncodeToString(checksum[:]), Kind: AssetKindArchive,
			}},
		}
		doc, _ := json.Marshal(manifest)
		switch file {
		case "manifest.json":
			_, _ = w.Write(doc)
		case "manifest.json.sig":
			sig, _ := SignManifest(doc, priv)
			if tag == "v2.0.0-beta.12" {
				sig, _ = SignManifest([]byte("wrong manifest"), priv)
			}
			_, _ = w.Write([]byte(sig))
		case "botora.zip":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base = srv.URL

	tests := []struct {
		name, channel, current, releasePath, want string
		available                                 bool
	}{
		{"Stable skips prereleases", ChannelStable, "1.8.0", "", "1.9.0", true},
		{"Stable before the first final release", ChannelStable, "1.8.0", "/prereleases-only", "", false},
		{"Beta orders numeric prereleases across pages", ChannelBeta, "1.9.0", "", "2.0.0-beta.10", true},
		{"switching to Stable cannot downgrade", ChannelStable, "2.0.0-beta.10", "", "1.9.0", false},
		{"equal precedence cannot update", ChannelBeta, "2.0.0+other-build", "/final", "2.0.0+release-build.01", false},
		{"Beta receives the final release", ChannelBeta, "2.0.0-beta.10", "/final", "2.0.0+release-build.01", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := Options{
				CurrentVersion: tt.current,
				Channel:        tt.channel,
				DataDir:        t.TempDir(),
				PublicKey:      pub,
				SchemaVersion:  30,
				GitHubAPIBase:  base + tt.releasePath,
				EnvironmentOverride: &Environment{
					Kind: KindLinuxWritable,
				},
			}
			result, err := Check(t.Context(), opts)
			if err != nil || result.Manifest.Version != tt.want || result.UpdateAvailable != tt.available || result.CheckedAt == "" {
				t.Fatalf("Check = %+v, %v", result, err)
			}
			if tt.want != "" && !tt.available {
				if _, err := Download(t.Context(), opts, result, nil); err == nil {
					t.Fatal("downloaded an older or equivalent version")
				}
			}
			if tt.available && result.Manifest.Channel == ChannelStable && tt.channel == ChannelBeta {
				if _, err := Download(t.Context(), opts, result, nil); err != nil {
					t.Fatal(err)
				}
				staged, err := LoadStaged(opts.DataDir, opts)
				if err != nil || staged == nil || staged.Source.Channel != ChannelBeta || staged.Manifest.Channel != ChannelStable {
					t.Fatalf("LoadStaged = %+v, %v", staged, err)
				}
				if err := VerifyStagedIntegrity(*staged, opts); err != nil {
					t.Fatal(err)
				}
				if _, err := verifiedStagedAsset(*staged, opts.EnvironmentOverride.Kind, "2.0.1", opts.SchemaVersion, opts.PublicKey); err == nil {
					t.Fatal("accepted a staged downgrade")
				}
			}
		})
	}
}
