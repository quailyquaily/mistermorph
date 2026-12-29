package pluginjs

import "github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"

type (
	MediaItem           = jsvm.MediaItem
	InboundEvent        = jsvm.InboundEvent
	ApprovalClickEvent  = jsvm.ApprovalClickEvent
	QuestionClickEvent  = jsvm.QuestionClickEvent
	QuestionClickResult = jsvm.QuestionClickResult
	StatusReport        = jsvm.StatusReport
	DownloadedMedia     = jsvm.DownloadedMedia
	JSThrowError        = jsvm.JSThrowError
)
