package terminal

import (
	"context"

	"github.com/igorzygin/dsx/internal/domain"
)

type RTCSettingsRepo interface {
	LoadRTCSettings(context.Context) (domain.RTCSettings, error)
	SaveRTCSettings(context.Context, domain.RTCSettings) error
}
