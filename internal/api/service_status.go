package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

const internalStatusPath = "/api/v1/health/service-status"
const publicStatusPath = "/api/v1/public/service-status"
const statusSettingsPath = "/api/v1/settings/service-status"

type statusSummary struct {
	Total       int `json:"total"`
	Operational int `json:"operational"`
	Degraded    int `json:"degraded"`
	Unavailable int `json:"unavailable"`
	Unknown     int `json:"unknown"`
}

type statusOverview struct {
	EmptyReason string        `json:"emptyReason,omitempty"`
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	Days        int           `json:"days"`
	Range       string        `json:"range"`
	Overall     string        `json:"overall"`
	Summary     statusSummary `json:"summary"`
	UpdatedAt   time.Time     `json:"updatedAt"`
	Limited     bool          `json:"limited,omitempty"`
}

// Public and internal DTOs deliberately use different item types. An anonymous
// response cannot serialize internal IDs even if the storage projection grows.
type publicStatusDay struct {
	Date             string    `json:"date"`
	Status           string    `json:"status"`
	Covered          bool      `json:"covered"`
	CheckSuccessRate *float64  `json:"checkSuccessRate,omitempty"`
	Start            time.Time `json:"startUtc"`
	End              time.Time `json:"endUtc"`
	Successful       int       `json:"successfulChecks"`
	Failed           int       `json:"failedChecks"`
	Unknown          int       `json:"unknownResults"`
}

type publicStatusItem struct {
	Name               string            `json:"name"`
	Description        string            `json:"description,omitempty"`
	Category           string            `json:"category,omitempty"`
	Status             string            `json:"status"`
	Days               []publicStatusDay `json:"days"`
	CheckSuccessRate   *float64          `json:"checkSuccessRate,omitempty"`
	CoveredDays        int               `json:"coveredDays"`
	ConclusiveRate     *float64          `json:"conclusiveRate,omitempty"`
	ConclusiveResults  int               `json:"conclusiveResults"`
	RecordedResults    int               `json:"recordedResults"`
	LastCompletedCheck *time.Time        `json:"lastCompletedCheckUtc,omitempty"`
}

func publicStatusProjection(row storage.StatusItem) publicStatusItem {
	item := publicStatusItem{Name: row.Name, Description: row.Description, Category: row.Category, Status: row.Status,
		CheckSuccessRate: row.CheckSuccessRate, CoveredDays: row.CoveredDays, Days: make([]publicStatusDay, 0, len(row.Days)),
		ConclusiveRate: row.ConclusiveRate, ConclusiveResults: row.ConclusiveResults, RecordedResults: row.RecordedResults, LastCompletedCheck: row.LastCompletedCheck}
	for _, day := range row.Days {
		out := publicStatusDay{Date: day.Date, Status: day.Status, Start: day.Start, End: day.End,
			Successful: day.Successful, Failed: day.Unsuccessful, Unknown: day.Unknown,
			Covered: day.CheckSuccessRate != nil, CheckSuccessRate: day.CheckSuccessRate}
		item.Days = append(item.Days, out)
	}
	return item
}

type publicStatusDTO struct {
	statusOverview
	Items []publicStatusItem `json:"items"`
}

type internalStatusDTO struct {
	statusOverview
	Items []storage.InternalStatusItem `json:"items"`
}

func evaluateStatus(rows []storage.InternalStatusItem, limited bool) (statusSummary, string) {
	var summary statusSummary
	for _, row := range rows {
		summary.Total++
		switch row.Status {
		case storage.StatusOperational:
			summary.Operational++
		case storage.StatusDegraded:
			summary.Degraded++
		case storage.StatusUnavailable:
			summary.Unavailable++
		default:
			summary.Unknown++
		}
	}
	switch {
	case summary.Unavailable > 0:
		return summary, storage.StatusUnavailable
	case summary.Degraded > 0:
		return summary, storage.StatusDegraded
	case summary.Total > 0 && summary.Total == summary.Operational && !limited:
		return summary, storage.StatusOperational
	default:
		return summary, storage.StatusUnknown
	}
}

var statusFilterID = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func internalStatusFilter(r *http.Request) (storage.StatusFilter, bool) {
	filter := storage.StatusFilter{}
	if len(r.URL.RawQuery) > 800 {
		return filter, false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || query.Has("days") && query.Has("range") {
		return filter, false
	}
	for key, values := range query {
		if len(values) != 1 {
			return filter, false
		}
		value := values[0]
		switch key {
		case "layout":
			if value != "all" && value != "configured" {
				return filter, false
			}
			filter.AllMonitored = value == "all"
		case "days":
			days, err := strconv.Atoi(value)
			if err != nil || !storage.IsStatusRange(days) {
				return filter, false
			}
			filter.Days = days
		case "range":
			if !storage.IsStatusHistoryRange(value) {
				return filter, false
			}
			filter.Range = value
		case "environmentId", "categoryId", "checkId":
			if !statusFilterID.MatchString(value) {
				return filter, false
			}
			if key == "environmentId" {
				filter.Environment = value
			} else if key == "checkId" {
				filter.CheckIDs = []string{value}
			} else {
				filter.Category = value
			}
		case "search":
			if len(value) > 160 {
				return filter, false
			}
			filter.Search = strings.TrimSpace(value)
		default:
			return filter, false
		}
	}
	return filter, len(filter.CheckIDs) == 0 || filter.AllMonitored
}

func registerServiceStatus(mux, secureMux *http.ServeMux, db *storage.Database, cfg *config.Config, operational *storage.OperationalSettings, tlsManager *servertls.Manager) {
	applyRuntimeContext := func(f storage.StatusFilter) storage.StatusFilter {
		f.Tolerance = cfg.Health.CheckInterval
		if operational != nil {
			f.Tolerance = operational.HealthScheduleInterval()
		}
		f.DisableAgents = !cfg.Agents.Enabled
		return f
	}
	failure := func(w http.ResponseWriter) {
		publicError(w, http.StatusServiceUnavailable, "status_unavailable", "Service status is temporarily unavailable.", nil)
	}
	missing := func(w http.ResponseWriter) {
		publicError(w, http.StatusNotFound, "status_unavailable", "Service status is unavailable.", nil)
	}
	projection := func(w http.ResponseWriter, r *http.Request, preview bool) {
		query, queryErr := url.ParseQuery(r.URL.RawQuery)
		rangeValue := query.Get("range")
		if queryErr != nil || len(r.URL.RawQuery) > 32 || len(query) > 0 &&
			(len(query) != 1 || len(query["range"]) != 1 || !storage.IsStatusHistoryRange(rangeValue)) {
			publicError(w, http.StatusBadRequest, "validation_failed", "Select a supported history range.", nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		settings, err := db.PublicStatusSettings(ctx)
		if err != nil {
			failure(w)
			return
		}
		if !preview && !settings.Enabled {
			missing(w)
			return
		}
		now := time.Now().UTC()
		if rangeValue == "" {
			rangeValue = storage.StatusHistoryRange(settings.Range, settings.Days)
		}
		rows, limited, err := db.ComposedStatus(ctx, settings, applyRuntimeContext(storage.StatusFilter{Public: true, Range: rangeValue}), now)
		if err != nil {
			failure(w)
			return
		}
		// Recheck the publication switch after the query. A settings change
		// during an in-flight query must not return the previous snapshot.
		live, err := db.PublicStatusSettings(ctx)
		if err != nil {
			failure(w)
			return
		}
		if !preview && !live.Enabled {
			missing(w)
			return
		}
		if live.Revision != settings.Revision {
			failure(w)
			return
		}
		out := publicStatusDTO{Items: make([]publicStatusItem, 0, len(rows))}
		out.Title, out.Description, out.Days = settings.Title, settings.Description, settings.Days
		out.Range = rangeValue
		out.UpdatedAt, out.Limited = now, limited
		out.Summary, out.Overall = evaluateStatus(rows, limited)
		for _, row := range rows {
			out.Items = append(out.Items, publicStatusProjection(row.StatusItem))
		}
		writeJSON(w, http.StatusOK, out)
	}
	// Enforce an independent anonymous budget even when the deployment has
	// disabled the authenticated limiter. Use socket peer attribution.
	slots := make(chan struct{}, 4)
	limit := newRateLimitMiddleware(config.RateLimitConfig{Enabled: true, RequestsPerMinute: 60, Burst: 12})
	mux.Handle("GET "+publicStatusPath, hardeningMiddleware(limit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			projection(w, r, false)
		default:
			w.Header().Set("Retry-After", "5")
			publicError(w, http.StatusTooManyRequests, "status_busy", "Service status is busy. Try again shortly.", nil)
		}
	}))))
	secureMux.HandleFunc("GET "+internalStatusPath, func(w http.ResponseWriter, r *http.Request) {
		filter, ok := internalStatusFilter(r)
		if !ok {
			publicError(w, 400, "validation_failed", "Use a supported history range and valid filters.", nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		now := time.Now().UTC()
		settings, err := db.PublicStatusSettings(ctx)
		if err != nil {
			failure(w)
			return
		}
		var rows []storage.InternalStatusItem
		var limited bool
		if filter.Range == "" && filter.Days == 0 {
			filter.Range = storage.StatusHistoryRange(settings.Range, settings.Days)
		}
		filter = applyRuntimeContext(filter)
		if filter.AllMonitored {
			rows, limited, err = db.ServiceStatus(ctx, filter, now)
		} else if settings.DefaultToMonitored && r.URL.Query().Get("layout") != "configured" {
			rows, limited, err = db.MonitoredStatus(ctx, filter, now)
		} else {
			rows, limited, err = db.ComposedStatus(ctx, settings, filter, now)
		}
		if err != nil {
			failure(w)
			return
		}
		summary, overall := evaluateStatus(rows, limited)
		emptyReason := ""
		if len(rows) == 0 {
			switch {
			case !filter.AllMonitored && len(settings.Groups) == 0 && (!settings.DefaultToMonitored || r.URL.Query().Get("layout") == "configured"):
				emptyReason = "NoConfiguredComponents"
			case filter.Search != "" || filter.Category != "" || filter.Environment != "":
				emptyReason = "NoMatchingComponents"
			case filter.AllMonitored:
				emptyReason = "NoMonitoredServices"
			default:
				emptyReason = "NoMatchingComponents"
			}
		}
		writeJSON(w, 200, internalStatusDTO{statusOverview: statusOverview{
			EmptyReason: emptyReason, Title: "Service Status", Days: filter.Days, Range: storage.StatusHistoryRange(filter.Range, filter.Days), Summary: summary, Overall: overall,
			UpdatedAt: now, Limited: limited}, Items: rows})
	})
	admin := func(w http.ResponseWriter, r *http.Request) bool {
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || principal.UserID == "" || principal.ApplicationKeyID != "" ||
			principal.Role == auth.RoleAutomation || len(principal.EnvironmentIDs) != 0 || !auth.HasScope(principal.Scopes, auth.ScopeAdmin) {
			adminError(w, storage.ErrAdminPermission)
			return false
		}
		return true
	}
	settingsResponse := func(w http.ResponseWriter, s storage.PublicStatusSettings) {
		var publicURL string
		origin := cfg.Server.PublicBaseURL
		if tlsManager != nil {
			origin = tlsManager.Status(time.Now()).PublicBaseURL
		}
		if base, err := url.Parse(origin); err == nil && base.Host != "" && (base.Scheme == "https" || base.Scheme == "http") {
			publicURL = (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/status"}).String()
		}
		writeJSON(w, 200, struct {
			storage.PublicStatusSettings
			PublicURL string `json:"publicUrl,omitempty"`
		}{s, publicURL})
	}
	secureMux.HandleFunc("GET "+statusSettingsPath+"/catalog", func(w http.ResponseWriter, r *http.Request) {
		if !admin(w, r) {
			return
		}
		items, err := db.StatusCatalog(r.Context())
		if !adminError(w, err) {
			writeJSON(w, 200, map[string]any{"items": items})
		}
	})
	secureMux.HandleFunc("POST "+statusSettingsPath+"/preview", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Settings storage.PublicStatusSettings `json:"settings"`
			Public   bool                         `json:"public"`
		}
		if !admin(w, r) || !adminCollectionDecode(w, r, &input) {
			return
		}
		if !storage.IsStatusHistoryRange(storage.StatusHistoryRange(input.Settings.Range, input.Settings.Days)) ||
			input.Settings.Range == "" && !storage.IsStatusRange(input.Settings.Days) {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		if adminError(w, db.ValidateStatusComposition(r.Context(), input.Settings)) {
			return
		}
		now := time.Now().UTC()
		rangeValue := storage.StatusHistoryRange(input.Settings.Range, input.Settings.Days)
		rows, limited, err := db.ComposedStatus(r.Context(), input.Settings, applyRuntimeContext(storage.StatusFilter{Public: input.Public, Range: rangeValue}), now)
		if adminError(w, err) {
			return
		}
		overview := statusOverview{Title: input.Settings.Title, Description: input.Settings.Description, Days: input.Settings.Days, Range: rangeValue, UpdatedAt: now, Limited: limited}
		overview.Summary, overview.Overall = evaluateStatus(rows, limited)
		w.Header().Set("Cache-Control", "no-store")
		if input.Public {
			out := publicStatusDTO{statusOverview: overview, Items: []publicStatusItem{}}
			for _, row := range rows {
				out.Items = append(out.Items, publicStatusProjection(row.StatusItem))
			}
			writeJSON(w, 200, out)
		} else {
			writeJSON(w, 200, internalStatusDTO{statusOverview: overview, Items: rows})
		}
	})
	secureMux.HandleFunc("GET "+statusSettingsPath+"/preview", func(w http.ResponseWriter, r *http.Request) {
		if admin(w, r) {
			projection(w, r, true)
		}
	})
	secureMux.HandleFunc("GET "+statusSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		if !admin(w, r) {
			return
		}
		settings, err := db.PublicStatusSettings(r.Context())
		if !adminError(w, err) {
			settingsResponse(w, settings)
		}
	})
	secureMux.HandleFunc("PUT "+statusSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		var settings storage.PublicStatusSettings
		if !admin(w, r) || !adminCollectionDecode(w, r, &settings) {
			return
		}
		settings, err := db.SetPublicStatusSettings(r.Context(), adminActor(r), settings)
		if !adminError(w, err) {
			settingsResponse(w, settings)
		}
	})
	secureMux.HandleFunc("GET "+statusSettingsPath+"/checks/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !admin(w, r) {
			return
		}
		id := r.PathValue("id")
		if !statusFilterID.MatchString(id) {
			adminError(w, sql.ErrNoRows)
			return
		}
		value, err := db.StatusVisibility(r.Context(), id)
		if !adminError(w, err) {
			writeJSON(w, 200, value)
		}
	})
	secureMux.HandleFunc("PUT "+statusSettingsPath+"/checks/{id}", func(w http.ResponseWriter, r *http.Request) {
		var value storage.StatusVisibility
		if !admin(w, r) || !adminDecode(w, r, &value) {
			return
		}
		id := r.PathValue("id")
		if !statusFilterID.MatchString(id) {
			adminError(w, sql.ErrNoRows)
			return
		}
		value, err := db.SetStatusVisibility(r.Context(), adminActor(r), id, value)
		if !adminError(w, err) {
			writeJSON(w, 200, value)
		}
	})
}
