package server

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/usage"
)

// registerUsage registers the routes of the Utilizzo block (plan limits and tokens of Claude and Codex).
func registerUsage(mux *http.ServeMux, a *authRoutes, d Deps) {
	svc := usage.New(usage.DefaultDirs())
	if d.DB != nil && d.DataDir != "" {
		// The limits are those of the account GodCLI starts Claude with, not always ~/.claude's.
		acc := agentcfg.New(d.DB, d.DataDir)
		svc.Accounts = func() (string, []string) {
			var all []string
			for _, p := range acc.Profiles("claude") {
				all = append(all, p.Dir)
			}
			return acc.Active(context.Background(), "claude").Dir, all
		}
	}
	svc.UsageURL = usage.EndpointFromEnv(os.Getenv)
	(&usageRoutes{auth: a, svc: svc}).register(mux)
}

type usageRoutes struct {
	auth *authRoutes
	svc  *usage.Service
}

func (ur *usageRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/usage/{provider}", ur.auth.RequireUser(http.HandlerFunc(ur.report)))
}

// report answers GET /api/usage/{provider}?days=30&tz=Europe/Rome&tzOffset=60: the limits and the
// tokens per day of claude or codex. tz is the browser's zone for the day boundaries; tzOffset
// (minutes east of UTC) is used when the server does not know that zone. With only=limits (claude
// only) it answers just the limits, without reading the history.
func (ur *usageRoutes) report(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if provider != usage.ProviderClaude && provider != usage.ProviderCodex {
		writeCoded(w, http.StatusNotFound, "UNKNOWN_PROVIDER", "unknown agent")
		return
	}
	q := r.URL.Query()
	if q.Get("only") == "limits" && provider == usage.ProviderClaude {
		l := ur.svc.ClaudeLimits()
		writeJSON(w, http.StatusOK, usage.Report{Provider: provider, Limits: l, SignedIn: l.Status != usage.StatusSignedOut})
		return
	}
	days, _ := strconv.Atoi(q.Get("days"))
	writeJSON(w, http.StatusOK, ur.svc.Report(provider, days, usageZone(q.Get("tz"), q.Get("tzOffset"))))
}

// usageZone is the named zone, else a fixed offset in minutes (bounded to ±14 h), else the server's.
func usageZone(name, offset string) *time.Location {
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	if m, err := strconv.Atoi(offset); err == nil && m >= -14*60 && m <= 14*60 {
		return time.FixedZone("UTC"+offsetLabel(m), m*60)
	}
	return time.Local
}

func offsetLabel(m int) string {
	sign := "+"
	if m < 0 {
		sign, m = "-", -m
	}
	return sign + strconv.Itoa(m/60) + ":" + strconv.Itoa(m%60/10) + strconv.Itoa(m%10)
}
