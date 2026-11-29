package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

func readJoinRefresh(root string) *controllink.JoinRefresh {
	data, err := os.ReadFile(filepath.Join(root, controllink.JoinRefreshFile))
	var refresh controllink.JoinRefresh
	if err != nil || len(data) > 512 || json.Unmarshal(data, &refresh) != nil ||
		len(refresh.Setup) != 8 || !controllink.IsHostID(refresh.Setup) ||
		!controllink.IsCodeID(refresh.Original) || !controllink.IsCodeID(refresh.Marker) {
		return nil
	}
	return &refresh
}

func refreshJoinCode(ctx context.Context, refresh *controllink.JoinRefresh, code *controllink.Code, private []byte, file string,
	metadata func(context.Context, string) string) {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	registered := code.ID() != refresh.Original
	var last string
	for delay := time.Second; ctx.Err() == nil; delay = min(2*delay, enrolMaxDelay) {
		workspace := metadata(ctx, "id")
		if workspace != "" {
			if !registered {
				registered = pendingJoinExchange(ctx, refresh, workspace, 0, code, private) == "registered"
			}
			if registered {
				attempt := latestJoinMarker(refresh.Marker, metadata(ctx, "tags"))
				if attempt > 1 {
					fresh := pendingJoinExchange(ctx, refresh, workspace, attempt, code, private)
					if fresh != "" && fresh != last && replaceJoinCode(file, fresh) == nil {
						last = fresh
					}
				}
			}
		}
		if !waitToEnrol(ctx, delay) {
			return
		}
	}
}

func latestJoinMarker(marker, tags string) int64 {
	prefix := "agentloops-join-" + marker + "-"
	var latest int64
	for _, tag := range strings.Fields(tags) {
		if suffix, ok := strings.CutPrefix(tag, prefix); ok {
			attempt, err := strconv.ParseInt(suffix, 10, 64)
			if err == nil && controllink.PendingJoinMarkerID(marker, attempt) == tag {
				latest = max(latest, attempt)
			}
		}
	}
	return latest
}

func pendingJoinExchange(ctx context.Context, refresh *controllink.JoinRefresh, workspace string, attempt int64,
	code *controllink.Code, private []byte) string {
	if !strings.HasPrefix(code.URL, "https://") {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	id := controllink.PendingJoinIdentity(refresh.Setup, attempt)
	credentials := controllink.Credentials{Identity: id, Kind: "host", ControlKey: code.ControlKey}
	var secret []byte
	if attempt == 0 {
		secret = code.Secret
		credentials.PublicKey, _ = controllink.PublicKey(private)
	}
	key, err := controllink.PendingJoinKey(private, code.ControlKey, secret, id)
	if err != nil {
		return ""
	}
	credentials.Key = key
	lines, _, err := controllink.Join(ctx, code.URL, code.Pin, credentials)
	if err != nil {
		return ""
	}
	defer lines.Close()
	encoded, _ := json.Marshal(workspace)
	if lines.Write(ctx, string(encoded)) != nil {
		return ""
	}
	line, err := lines.Read(ctx)
	var result string
	if err != nil || json.Unmarshal([]byte(line), &result) != nil {
		return ""
	}
	return result
}

var dropletMetadataClient = &http.Client{
	Transport:     &http.Transport{},
	Timeout:       3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func dropletMetadata(ctx context.Context, item string) string {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://169.254.169.254/metadata/v1/"+item, nil)
	if err != nil {
		return ""
	}
	response, err := dropletMetadataClient.Do(request)
	if err != nil {
		return ""
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 16<<10))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func replaceJoinCode(file, code string) error {
	// store-bounds: not a store: atomically replaces the one enrolment code file
	tmp, err := os.CreateTemp(filepath.Dir(file), ".join-code-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(code)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}
