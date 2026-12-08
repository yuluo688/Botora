package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

const (
	DefaultRepo           = "yuluo688/Botora"
	githubReleasesPerPage = 30
	maxReleasePageBytes   = 8 << 20
)

type githubReleaseAsset struct {
	Name        string `json:"name"`
	APIURL      string `json:"url"`
	DownloadURL string `json:"browser_download_url"`
}

type githubRelease struct {
	TagName    string               `json:"tag_name"`
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Assets     []githubReleaseAsset `json:"assets"`
}

func (r githubRelease) assetURL(name string, useAPI bool) string {
	for _, asset := range r.Assets {
		if asset.Name == name {
			if useAPI {
				return asset.APIURL
			}
			return asset.DownloadURL
		}
	}
	return ""
}

type releaseCandidate struct {
	release      githubRelease
	version      SemVer
	manifestURL  string
	signatureURL string
}

func listReleaseCandidates(ctx context.Context, client *http.Client, apiBase, channel, token string) ([]releaseCandidate, error) {
	var candidates []releaseCandidate
	for page := 1; ; page++ {
		rawURL := fmt.Sprintf("%s/repos/%s/releases?per_page=%d&page=%d", apiBase, DefaultRepo, githubReleasesPerPage, page)
		releases, hasNext, err := fetchReleasePage(ctx, client, rawURL, token)
		if err != nil {
			return nil, err
		}
		for _, release := range releases {
			version, err := ParseVersion(release.TagName)
			if err != nil || release.Draft || (channel == ChannelStable && (release.Prerelease || len(version.PreRelease) != 0)) {
				continue
			}
			manifestURL := release.assetURL("manifest.json", token != "")
			signatureURL := release.assetURL("manifest.json.sig", token != "")
			if manifestURL == "" || signatureURL == "" {
				continue
			}
			candidates = append(candidates, releaseCandidate{release, version, manifestURL, signatureURL})
		}
		if !hasNext {
			break
		}
	}
	slices.SortStableFunc(candidates, func(a, b releaseCandidate) int {
		return b.version.Compare(a.version)
	})
	return candidates, nil
}

func fetchReleasePage(ctx context.Context, client *http.Client, rawURL, token string) ([]githubRelease, bool, error) {
	if err := validateDownloadURL(rawURL); err != nil {
		return nil, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "Botora-Updater/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleasePageBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(body) > maxReleasePageBytes {
		return nil, false, errors.New("响应大小超过安全限制")
	}
	var releases []githubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, false, err
	}
	hasNext := strings.Contains(strings.Join(resp.Header.Values("Link"), ","), `rel="next"`)
	return releases, hasNext, nil
}
