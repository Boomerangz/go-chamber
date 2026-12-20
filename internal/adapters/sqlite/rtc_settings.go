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
	err := r.read.QueryRowContext(ctx, `
		SELECT r.enabled, r.ice_servers, r.network_interface,
		       COALESCE(s.signaling_url, ''), COALESCE(s.signaling_secret, '')
		FROM rtc_settings r
		LEFT JOIN rtc_signaling_settings s ON s.singleton = r.singleton
		WHERE r.singleton = 1`).
		Scan(&settings.Enabled, &servers, &settings.Interface, &settings.SignalingURL, &settings.SignalingSecret)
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
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO rtc_settings (singleton, enabled, ice_servers, network_interface) VALUES (1, ?, ?, ?)
		ON CONFLICT(singleton) DO UPDATE SET enabled=excluded.enabled, ice_servers=excluded.ice_servers, network_interface=excluded.network_interface`,
		settings.Enabled, string(servers), settings.Interface); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO rtc_signaling_settings (singleton, signaling_url, signaling_secret) VALUES (1, ?, ?)
		ON CONFLICT(singleton) DO UPDATE SET signaling_url=excluded.signaling_url, signaling_secret=excluded.signaling_secret`,
		settings.SignalingURL, settings.SignalingSecret); err != nil {
		return err
	}
	return tx.Commit()
}
