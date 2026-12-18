package terminal

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type RTCSettingsRepo interface {
	LoadRTCSettings(context.Context) (domain.RTCSettings, error)
	SaveRTCSettings(context.Context, domain.RTCSettings) error
}
