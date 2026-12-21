package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// About: what the settings page shows of this workbench and the agents it
// runs, as `agent-workbench doctor` prints it.

// Autostart describes whether the workbench starts at login; the command,
// which installs it, sets it.
var Autostart func() string

// claudeFeatures are the optional Claude flags the workbench uses when the
// CLI has them (agentCommand).
var claudeFeatures = []string{"--include-hook-events", "--prompt-suggestions"}

type aboutAgent struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
	// Claude: the optional flags it takes, and those it lacks.
	Features []string `json:"features,omitempty"`
	Missing  []string `json:"missing,omitempty"`
	// Where the program comes from ("setting" or "path"), the home it uses
	// and where that comes from ("setting", "environment" or "default").
	Source     string `json:"source,omitempty"`
	Home       string `json:"home,omitempty"`
	HomeSource string `json:"homeSource,omitempty"`
}

// cliVersions keeps one --version answer per agent, for its binary's path,
// size and modification time: asked again only after an update.
var cliVersions struct {
	sync.Mutex
	byAgent map[string][3]string // key, version, error
}

func cliVersion(name, path string) (version, failure string) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err.Error()
	}
	key := fmt.Sprint(path, info.Size(), info.ModTime().UnixNano())
	cliVersions.Lock()
	cached, ok := cliVersions.byAgent[name]
	cliVersions.Unlock()
	if ok && cached[0] == key {
		return cached[1], cached[2]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	version = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if err != nil {
		failure = err.Error()
	}
	cliVersions.Lock()
	if cliVersions.byAgent == nil {
		cliVersions.byAgent = map[string][3]string{}
	}
	cliVersions.byAgent[name] = [3]string{key, version, failure}
	cliVersions.Unlock()
	return version, failure
}

func (m *Manager) aboutAgent(name string) aboutAgent {
	a := aboutAgent{Name: name, Source: "path"}
	a.Home, a.HomeSource = m.agentHome(name)
	if m.Agents().of(name).Path != "" {
		a.Source = "setting"
	}
	run, err := m.cli(name)
	if err != nil {
		a.Error = "not found on PATH"
		return a
	}
	path := run.Binary
	a.Path = path
	a.Version, a.Error = cliVersion(name, path)
	if name == "claude" {
		took := map[string]bool{}
		for _, f := range claudeTakes(path, claudeFeatures...) {
			took[f] = true
			a.Features = append(a.Features, f)
		}
		for _, f := range claudeFeatures {
			if !took[f] {
				a.Missing = append(a.Missing, f)
			}
		}
	}
	return a
}

// about is the settings page's About tab.
func (s *Server) about() map[string]any {
	agents := make([]aboutAgent, len(allAgents))
	var wg sync.WaitGroup
	for i, name := range allAgents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			agents[i] = s.Manager.aboutAgent(name)
		}()
	}
	wg.Wait()
	counts := map[string]int{}
	if list, err := s.Manager.catalog.List(); err == nil {
		for _, ss := range list {
			if ss.ParentID == "" {
				counts[ss.Agent]++
			} else {
				counts["subagents"]++
			}
		}
	}
	workbench := map[string]any{
		"version":  Version,
		"build":    s.build,
		"go":       goruntime.Version(),
		"os":       goruntime.GOOS,
		"arch":     goruntime.GOARCH,
		"dataDir":  s.Manager.store.dir,
		"instance": instance,
		"listen":   s.listen,
		"engines":  s.mode,
		"repo":     "https://github.com/SlassGear/magi-dock",
		"license":  "MIT",
		"pid":      os.Getpid(),
		"platform": goruntime.GOOS + "/" + goruntime.GOARCH,
	}
	if !s.started.IsZero() {
		workbench["started"] = s.started.UTC().Format(time.RFC3339)
	}
	if Autostart != nil {
		workbench["autostart"] = Autostart()
	}
	return map[string]any{
		"workbench": workbench,
		"update":    s.aboutUpdate(),
		"agents":    agents,
		"data": map[string]any{
			"storageBytes":  s.Manager.store.Size(),
			"retentionDays": int(eventRetention / (24 * time.Hour)),
			"sessions":      counts,
		},
	}
}

// signedInLocked counts the pairing sign-ins still valid (s.mu held).
func (s *Server) signedInLocked() int {
	n, now := 0, time.Now()
	for _, expires := range s.auth {
		if now.Before(expires) {
			n++
		}
	}
	return n
}

// signOutOthersLocked ends every pairing sign-in except the one r makes
// (s.mu held); file previews granted to them end with them (files.go).
func (s *Server) signOutOthersLocked(r *http.Request) int {
	keep := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		if expires, ok := s.auth[c.Value]; ok && time.Now().Before(expires) {
			keep = c.Value
		}
	}
	ended := 0
	for key := range s.auth {
		if key != keep {
			delete(s.auth, key)
			ended++
		}
	}
	return ended
}

// releasesURL is where "Check for updates" looks; a variable for tests.
var releasesURL = "https://api.github.com/repos/SlassGear/magi-dock/releases/latest"

// GitHub answers its API 60 times an hour for each network address without
// sign-in, which a network shared by many uses up. The release page does
// not count against that: latestPageURL redirects to the newest release's
// page, and its files are at releaseDownloadBase/<tag>/<name>. Variables
// for tests.
var (
	latestPageURL       = "https://github.com/SlassGear/magi-dock/releases/latest"
	releaseDownloadBase = "https://github.com/SlassGear/magi-dock/releases/download"
)

// latestRelease remembers the last answer for ten minutes: the check runs
// only when asked, and GitHub limits unauthenticated requests. apiUntil is
// when GitHub said its API answers this network again.
var latestRelease struct {
	sync.Mutex
	at       time.Time
	v        Release
	apiUntil time.Time
}

// Release is a published release: its tag, its page and its files.
type Release struct {
	Tag    string         `json:"tag_name"`
	Link   string         `json:"html_url"`
	Assets []ReleaseAsset `json:"assets"`
}

type ReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// AssetURL is where the release's file name is downloaded: as the API
// listed it, or at its fixed address when the release page told the tag.
func (r Release) AssetURL(name string) string {
	for _, a := range r.Assets {
		if a.Name == name && a.URL != "" {
			return a.URL
		}
	}
	return releaseDownloadBase + "/" + r.Tag + "/" + name
}

// LatestRelease is the newest published release (its tag and page).
func LatestRelease() (tag, link string, err error) {
	v, err := NewestRelease()
	return v.Tag, v.Link, err
}

// NewestRelease is the newest published release with its files: from
// GitHub's API, or from the release page when the API does not answer. The
// requests carry nothing about this machine or its user.
func NewestRelease() (Release, error) {
	latestRelease.Lock()
	defer latestRelease.Unlock()
	if latestRelease.v.Tag != "" && time.Since(latestRelease.at) < 10*time.Minute {
		return latestRelease.v, nil
	}
	var apiErr error
	if until := latestRelease.apiUntil; time.Now().Before(until) {
		apiErr = errors.New(apiLimited(until))
	} else {
		v, until, err := releaseFromAPI()
		if err == nil {
			latestRelease.at, latestRelease.v = time.Now(), v
			return v, nil
		}
		latestRelease.apiUntil, apiErr = until, err
	}
	v, err := releaseFromPage()
	if err != nil {
		return Release{}, fmt.Errorf("%v; the release page: %v", apiErr, err)
	}
	latestRelease.at, latestRelease.v = time.Now(), v
	return v, nil
}

func apiLimited(until time.Time) string {
	return "GitHub's limit of requests without sign-in from this network is used up until " + until.Local().Format("15:04")
}

// releaseFromAPI asks GitHub's API; when it says its limit is used up,
// until is when it answers again.
func releaseFromAPI() (v Release, until time.Time, err error) {
	req, _ := http.NewRequest("GET", releasesURL, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "agent-workbench")
	client := http.Client{Timeout: 8 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return v, until, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var body struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body)
		if until = limitedUntil(res); !until.IsZero() {
			return v, until, errors.New(apiLimited(until))
		}
		if body.Message != "" {
			return v, until, fmt.Errorf("GitHub answered %s: %s", res.Status, body.Message)
		}
		return v, until, fmt.Errorf("GitHub answered %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v); err != nil || v.Tag == "" {
		return Release{}, until, errors.New("unreadable release information")
	}
	return v, until, nil
}

// limitedUntil is when GitHub's API answers again, if res says its limit
// is used up (403 or 429 with no requests left, or Retry-After).
func limitedUntil(res *http.Response) time.Time {
	if res.StatusCode != 403 && res.StatusCode != 429 {
		return time.Time{}
	}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Now().Add(time.Duration(s) * time.Second)
	}
	if res.Header.Get("X-RateLimit-Remaining") != "0" {
		return time.Time{}
	}
	// The limit is per hour: a reset further off is this machine's clock
	// running behind GitHub's.
	hour := time.Now().Add(time.Hour)
	if t, err := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && time.Unix(t, 0).After(time.Now()) && time.Unix(t, 0).Before(hour) {
		return time.Unix(t, 0)
	}
	return hour
}

// releaseFromPage reads the newest release's tag from where the release
// page redirects: .../releases/tag/<tag>.
func releaseFromPage() (Release, error) {
	req, _ := http.NewRequest("GET", latestPageURL, nil)
	req.Header.Set("User-Agent", "agent-workbench")
	client := http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	res.Body.Close()
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return Release{}, fmt.Errorf("GitHub answered %s", res.Status)
	}
	link, err := res.Location()
	if err != nil {
		return Release{}, errors.New("GitHub did not say where the newest release is")
	}
	_, tag, ok := strings.Cut(link.Path, "/releases/tag/")
	if tag, _ = url.PathUnescape(tag); !ok || tag == "" || strings.Contains(tag, "/") {
		return Release{}, fmt.Errorf("GitHub sent %s, not a release", link)
	}
	return Release{Tag: tag, Link: link.String()}, nil
}

func forgetRelease() {
	latestRelease.Lock()
	latestRelease.v = Release{}
	latestRelease.Unlock()
}

// SetReleasesURL points the update check elsewhere (tests), and forgets
// the last answer.
func SetReleasesURL(u string) {
	latestRelease.Lock()
	defer latestRelease.Unlock()
	releasesURL, latestRelease.v, latestRelease.apiUntil = u, Release{}, time.Time{}
}

// SetReleasePages points the release page and its downloads elsewhere
// (tests).
func SetReleasePages(page, downloads string) {
	latestRelease.Lock()
	defer latestRelease.Unlock()
	latestPageURL, releaseDownloadBase, latestRelease.v = page, downloads, Release{}
}
