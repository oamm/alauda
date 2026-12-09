package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/company/service-registry/internal/config"
)

const operationalSetting = "core_operational_settings"

type OperationalChange struct {
	Revision  int64             `json:"revision"`
	Overrides map[string]string `json:"overrides"`
}

type OperationalValue struct {
	config.OperationalProperty
	Effective       string  `json:"effective"`
	Bootstrap       string  `json:"bootstrap"`
	BootstrapSource string  `json:"bootstrapSource"`
	Source          string  `json:"source"`
	Pending         *string `json:"pending,omitempty"`
	Override        *string `json:"override,omitempty"`
	Protected       bool    `json:"protected"`
}

type OperationalView struct {
	Revision int64              `json:"revision"`
	Items    []OperationalValue `json:"items"`
	CanEdit  bool               `json:"canEdit"`
}

type OperationalSettings struct {
	db         *Database
	policy     config.OperationalState
	mu         sync.Mutex
	stored     OperationalChange
	bootSource map[string]string
	boot       map[string]string
	apply      func(level slog.Level, interval time.Duration, perDestination int)
}

func OpenOperationalSettings(ctx context.Context, db *Database, cfg *config.Config) (*OperationalSettings, error) {
	policy := cfg.OperationalState()
	record, err := readOperational(ctx, db.QueryRow)
	if err != nil {
		return nil, err
	}
	if err := policy.Validate(record.Overrides); err != nil {
		return nil, errors.New("invalid saved Core operational settings")
	}
	s := &OperationalSettings{db: db, policy: policy, stored: record, boot: map[string]string{}, bootSource: map[string]string{}}
	for _, property := range policy.Properties {
		s.boot[property.Key], s.bootSource[property.Key] = s.resolve(record, property.Key)
	}
	return s, nil
}

type operationalReader func(context.Context, string, ...any) *sql.Row

func readOperational(ctx context.Context, query operationalReader) (OperationalChange, error) {
	var record OperationalChange
	var raw string
	err := query(ctx, "SELECT document,revision FROM application_settings WHERE setting_key=?", operationalSetting).Scan(&raw, &record.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return record, nil
	}
	if err != nil {
		return record, err
	}
	err = json.Unmarshal([]byte(raw), &record.Overrides)
	return record, err
}

func (s *OperationalSettings) resolve(record OperationalChange, key string) (value, source string) {
	if s.policy.Enforced[key] {
		return s.policy.Bootstrap[key], "Deployment enforcement"
	}
	if value, ok := record.Overrides[key]; ok {
		return value, "Application settings"
	}
	source = s.policy.Origins[key]
	if source == "" {
		source = "Bootstrap"
	}
	return s.policy.Bootstrap[key], source
}

func (s *OperationalSettings) WorkerCount() int {
	count, _ := strconv.Atoi(s.boot[config.WorkerCountProperty])
	return count
}

func (s *OperationalSettings) DiscoveryEnabled() bool {
	return s.boot[config.DiscoveryEnabledProperty] == "true"
}

func (s *OperationalSettings) StartupDuration(key string) time.Duration {
	seconds, _ := strconv.ParseFloat(s.boot[key], 64)
	return time.Duration(seconds * float64(time.Second))
}

func (s *OperationalSettings) applyLive() {
	if s.apply == nil {
		return
	}
	level, _ := s.resolve(s.stored, config.LogLevelProperty)
	interval, _ := s.resolve(s.stored, config.CheckIntervalProperty)
	limit, _ := s.resolve(s.stored, config.PerDestinationProperty)
	logLevel, _ := config.ParseLogLevel(level)
	seconds, _ := strconv.ParseFloat(interval, 64)
	perDestination, _ := strconv.Atoi(limit)
	s.apply(logLevel, time.Duration(seconds*float64(time.Second)), perDestination)
}

func (s *OperationalSettings) SetLiveConsumer(apply func(slog.Level, time.Duration, int)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apply = apply
	s.applyLive()
}

func (s *OperationalSettings) view() OperationalView {
	view := OperationalView{Revision: s.stored.Revision}
	for _, property := range s.policy.Properties {
		value, source := s.resolve(s.stored, property.Key)
		item := OperationalValue{OperationalProperty: property, Effective: value, Source: source, Bootstrap: s.policy.Bootstrap[property.Key], BootstrapSource: s.policy.Origins[property.Key], Protected: s.policy.Enforced[property.Key]}
		if override, ok := s.stored.Overrides[property.Key]; ok {
			item.Override = &override
		}
		if property.Behavior == "restart" {
			item.Effective = s.boot[property.Key]
			item.Source = s.bootSource[property.Key]
			if item.Effective != value {
				item.Pending = &value
			}
		}
		view.Items = append(view.Items, item)
	}
	return view
}

func (s *OperationalSettings) View() OperationalView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view()
}

func (s *OperationalSettings) HealthScheduleInterval() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, _ := s.resolve(s.stored, config.CheckIntervalProperty)
	seconds, _ := strconv.ParseFloat(value, 64)
	return time.Duration(seconds * float64(time.Second))
}

func (s *OperationalSettings) Save(ctx context.Context, actor AdminActor, next OperationalChange) (OperationalView, error) {
	if next.Revision < 0 || next.Overrides == nil {
		return OperationalView{}, ErrAdminInvalid
	}
	if err := s.policy.Validate(next.Overrides); err != nil {
		return OperationalView{}, fmt.Errorf("%w: %v", ErrAdminInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx)
	if err != nil {
		return OperationalView{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO application_settings(setting_key,document,revision) VALUES(?,'{}',0) ON CONFLICT(setting_key) DO NOTHING", operationalSetting); err != nil {
		return OperationalView{}, err
	}
	before, err := readOperational(ctx, tx.QueryRowContext)
	if err != nil {
		return OperationalView{}, err
	}
	if before.Revision != next.Revision {
		return OperationalView{}, ErrAdminConflict
	}
	var changed []string
	for _, property := range s.policy.Properties {
		oldValue, oldSet := before.Overrides[property.Key]
		newValue, newSet := next.Overrides[property.Key]
		if oldSet == newSet && oldValue == newValue {
			continue
		}
		if s.policy.Enforced[property.Key] {
			return OperationalView{}, ErrAdminProtected
		}
		changed = append(changed, property.Key)
	}
	if len(changed) == 0 {
		s.publish(before)
		return s.view(), nil
	}
	raw, _ := json.Marshal(next.Overrides)
	result, err := tx.ExecContext(ctx, "UPDATE application_settings SET document=?,revision=revision+1 WHERE setting_key=? AND revision=?", string(raw), operationalSetting, before.Revision)
	if err != nil {
		return OperationalView{}, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return OperationalView{}, errors.Join(ErrAdminConflict, err)
	}
	if err := adminAudit(ctx, tx, actor, "settings.operational.update", "application_setting", operationalSetting, "Core operational settings changed", "success", nil, changed); err != nil {
		return OperationalView{}, err
	}
	if err = tx.Commit(); err != nil {
		return OperationalView{}, err
	}
	next.Revision++
	next.Overrides = maps.Clone(next.Overrides)
	s.publish(next)
	return s.view(), nil
}

func (s *OperationalSettings) publish(record OperationalChange) {
	if record.Revision > s.stored.Revision {
		s.stored = record
		s.applyLive()
	}
}

// Run reconciles live overrides committed by another Core sharing this database.
func (s *OperationalSettings) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			read, cancel := context.WithTimeout(ctx, 2*time.Second)
			record, err := readOperational(read, s.db.QueryRow)
			cancel()
			if err != nil || s.policy.Validate(record.Overrides) != nil {
				if ctx.Err() == nil {
					slog.Warn("Core could not reconcile operational settings")
				}
				continue
			}
			s.mu.Lock()
			s.publish(record)
			s.mu.Unlock()
		}
	}
}
