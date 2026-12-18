package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/terminal"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type rtcSettingsRepo struct{ db, read *sql.DB }

func (s *Store) RTCSettings() terminal.RTCSettingsRepo { return rtcSettingsRepo{s.db, s.read} }

func (r rtcSettingsRepo) LoadRTCSettings(ctx context.Context) (domain.RTCSettings, error) {
	var settings domain.RTCSettings
	var servers string
	err := r.read.QueryRowContext(ctx, `SELECT enabled, ice_servers, network_interface FROM rtc_settings WHERE singleton=1`).
		Scan(&settings.Enabled, &servers, &settings.Interface)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return domain.RTCSettings{}, err
	}
	err = json.Unmarshal([]byte(servers), &settings.ICEServers)
	return settings, err
}

func (r rtcSettingsRepo) SaveRTCSettings(ctx context.Context, settings domain.RTCSettings) error {
	servers, err := json.Marshal(settings.ICEServers)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO rtc_settings (singleton, enabled, ice_servers, network_interface) VALUES (1, ?, ?, ?)
		ON CONFLICT(singleton) DO UPDATE SET enabled=excluded.enabled, ice_servers=excluded.ice_servers, network_interface=excluded.network_interface`,
		settings.Enabled, string(servers), settings.Interface)
	return err
}
