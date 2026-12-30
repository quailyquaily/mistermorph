package channelopts

import (
	"testing"
	"time"
)

func TestBuildPrivateChannelRunOptions(t *testing.T) {
	r := stubConfigReader{
		"wechat.bot_token":       " tok ",
		"wechat.bot_id":          "bot@im.bot",
		"wechat.max_concurrency": 4,
		"whatsapp.api_token":     "wa",
		"whatsapp.task_timeout":  2 * time.Minute,
		"timeout":                time.Minute,
	}
	wechatCfg := WeChatConfigFromReader(r)
	wechat := BuildWeChatRunOptions(wechatCfg, false, true)
	if wechatCfg.BotToken != "tok" || wechatCfg.BotID != "bot@im.bot" || wechat.MaxConcurrency != 4 ||
		wechat.TaskTimeout != time.Minute || !wechat.InspectRequest || wechat.Plugin != nil {
		t.Fatalf("wechat = %+v (config %+v)", wechat, wechatCfg)
	}
	whatsappCfg := WhatsAppConfigFromReader(r)
	whatsapp := BuildWhatsAppRunOptions(whatsappCfg, true, false)
	if whatsappCfg.APIToken != "wa" || whatsapp.TaskTimeout != 2*time.Minute || !whatsapp.InspectPrompt || whatsapp.Plugin != nil {
		t.Fatalf("whatsapp = %+v (token %q)", whatsapp, whatsappCfg.APIToken)
	}
}
