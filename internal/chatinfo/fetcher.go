package chatinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
	"github.com/quailyquaily/mistermorph/internal/larkapi"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/telegramapi"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
)

const (
	defaultTelegramBaseURL = "https://api.telegram.org"
	defaultSlackBaseURL    = "https://slack.com/api"
	defaultLineBaseURL     = "https://api.line.me"
	defaultLarkBaseURL     = "https://open.feishu.cn/open-apis"
)

type FetcherOptions struct {
	HTTPClient       *http.Client
	TelegramBotToken string
	TelegramBaseURL  string
	// SlackBotToken and SlackBaseURL are what a Slack chat is looked up with. When SlackStateDir is
	// set, the built-in Slack plugin's own token and address in that state folder come first.
	SlackBotToken string
	SlackBaseURL  string
	SlackStateDir string
	// LineChannelToken and LineBaseURL are what a LINE group is looked up with. When LineStateDir
	// is set, the built-in LINE plugin's own token and address in that state folder come first.
	LineChannelToken string
	LineBaseURL      string
	LineStateDir     string
	// LarkAppID, LarkAppSecret and LarkBaseURL are what a Lark chat is looked up with. When
	// LarkStateDir is set, the built-in Lark plugin's own credentials and address in that state
	// folder come first.
	LarkAppID     string
	LarkAppSecret string
	LarkBaseURL   string
	LarkStateDir  string
}

type FetcherOptionsReader interface {
	GetString(string) string
}

func FetcherOptionsFromReader(reader FetcherOptionsReader) FetcherOptions {
	if reader == nil {
		return FetcherOptions{}
	}
	// The Telegram bot's token is the channel-telegram plugin's, else the legacy telegram.bot_token.
	telegramToken, telegramBaseURL := telegramlegacy.Credentials(context.Background(), reader)
	// The legacy Slack token: slack.bot_token as the config has it, then the environment variable.
	slackBotToken := strings.TrimSpace(reader.GetString("slack.bot_token"))
	if full, ok := reader.(slacklegacy.TokenReader); ok {
		slackBotToken = slacklegacy.BotToken(full)
	}
	// The legacy Lark credentials: lark.* as the config has them, then the environment variables.
	larkAppID, larkAppSecret := strings.TrimSpace(reader.GetString("lark.app_id")), strings.TrimSpace(reader.GetString("lark.app_secret"))
	if full, ok := reader.(larklegacy.TokenReader); ok {
		larkAppID, larkAppSecret = larklegacy.AppID(full), larklegacy.AppSecret(full)
	}
	// The legacy LINE token: line.channel_access_token as the config has it, then the variable.
	lineToken := strings.TrimSpace(reader.GetString("line.channel_access_token"))
	if full, ok := reader.(linelegacy.TokenReader); ok {
		lineToken = linelegacy.AccessToken(full)
	}
	stateDir := pathutil.ResolveStateDir(reader.GetString("file_state_dir"))
	return FetcherOptions{
		TelegramBotToken: telegramToken,
		TelegramBaseURL:  telegramBaseURL,
		SlackBotToken:    slackBotToken,
		SlackBaseURL:     strings.TrimSpace(reader.GetString("slack.base_url")),
		SlackStateDir:    stateDir,
		LineChannelToken: lineToken,
		LineBaseURL:      strings.TrimSpace(reader.GetString("line.base_url")),
		LineStateDir:     stateDir,
		LarkAppID:        larkAppID,
		LarkAppSecret:    larkAppSecret,
		LarkBaseURL:      strings.TrimSpace(reader.GetString("lark.base_url")),
		LarkStateDir:     pathutil.ResolveStateDir(reader.GetString("file_state_dir")),
	}
}

type Fetcher struct {
	client           *http.Client
	telegramBotToken string
	telegramBaseURL  string
	slackBotToken    string
	slackBaseURL     string
	slackStateDir    string
	lineChannelToken string
	lineBaseURL      string
	lineStateDir     string
	larkStateDir     string

	// larkMu guards the Lark credentials in use and the token client made with them.
	larkMu          sync.Mutex
	larkCreds       larklegacy.Credentials
	larkTokenClient *larkapi.TenantTokenClient
}

func NewFetcher(opts FetcherOptions) *Fetcher {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	larkCreds := larklegacy.Credentials{
		AppID:     strings.TrimSpace(opts.LarkAppID),
		AppSecret: strings.TrimSpace(opts.LarkAppSecret),
		BaseURL:   baseURLOrDefault(opts.LarkBaseURL, defaultLarkBaseURL),
	}
	return &Fetcher{
		client:           client,
		telegramBotToken: strings.TrimSpace(opts.TelegramBotToken),
		telegramBaseURL:  baseURLOrDefault(opts.TelegramBaseURL, defaultTelegramBaseURL),
		slackBotToken:    strings.TrimSpace(opts.SlackBotToken),
		slackBaseURL:     baseURLOrDefault(opts.SlackBaseURL, defaultSlackBaseURL),
		slackStateDir:    strings.TrimSpace(opts.SlackStateDir),
		lineChannelToken: strings.TrimSpace(opts.LineChannelToken),
		lineBaseURL:      baseURLOrDefault(opts.LineBaseURL, defaultLineBaseURL),
		lineStateDir:     strings.TrimSpace(opts.LineStateDir),
		larkStateDir:     strings.TrimSpace(opts.LarkStateDir),
		larkCreds:        larkCreds,
		larkTokenClient:  larkapi.NewTenantTokenClient(client, larkCreds.BaseURL, larkCreds.AppID, larkCreds.AppSecret),
	}
}

// larkAccess is the token client and Open API address a Lark chat is looked up with: the ones
// the fetcher was made with, under the built-in Lark plugin's own settings, which may have been
// saved since.
func (f *Fetcher) larkAccess() (*larkapi.TenantTokenClient, string) {
	f.larkMu.Lock()
	defer f.larkMu.Unlock()
	if f.larkStateDir != "" {
		creds := f.larkCreds
		own := larklegacy.OwnSendCredentials(f.larkStateDir)
		if own.AppID != "" {
			creds.AppID = own.AppID
		}
		if own.AppSecret != "" {
			creds.AppSecret = own.AppSecret
		}
		if own.BaseURL != "" {
			creds.BaseURL = baseURLOrDefault(own.BaseURL, defaultLarkBaseURL)
		}
		if creds != f.larkCreds {
			f.larkCreds = creds
			f.larkTokenClient = larkapi.NewTenantTokenClient(f.client, creds.BaseURL, creds.AppID, creds.AppSecret)
		}
	}
	return f.larkTokenClient, f.larkCreds.BaseURL
}

func (f *Fetcher) RefreshChatInfo(ctx context.Context, chatID string) (Info, error) {
	chatID, err := NormalizeChatID(chatID)
	if err != nil {
		return Info{}, err
	}
	protocol, _, _ := refid.Parse(chatID)
	switch protocol {
	case "tg":
		return f.fetchTelegram(ctx, chatID)
	case "slack":
		return f.fetchSlack(ctx, chatID)
	case "line":
		return f.fetchLine(ctx, chatID)
	case "lark":
		return f.fetchLark(ctx, chatID)
	case "wechat", "whatsapp", "bluesky", "x":
		// These chats are private chats with one user, and there is no chat info to fetch.
		return Info{ChatID: chatID, Platform: protocol, Type: "private"}, nil
	case "mixin", "discord":
		// The runtime writes or keeps the conversation's fields; there is nothing to fetch here.
		return Info{ChatID: chatID, Platform: protocol}, nil
	default:
		return Info{}, fmt.Errorf("unsupported chat_id: %s", chatID)
	}
}

func (f *Fetcher) fetchTelegram(ctx context.Context, chatID string) (Info, error) {
	if f == nil || f.telegramBotToken == "" {
		return Info{}, fmt.Errorf("telegram bot token is required")
	}
	numericChatID, _, err := refid.ParseTelegramChatIDHint(chatID)
	if err != nil {
		return Info{}, err
	}
	reqURL, err := url.Parse(joinURL(f.telegramBaseURL, "/bot"+f.telegramBotToken+"/getChat"))
	if err != nil {
		return Info{}, err
	}
	q := reqURL.Query()
	q.Set("chat_id", strconv.FormatInt(numericChatID, 10))
	reqURL.RawQuery = q.Encode()
	var resp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			ID        int64  `json:"id"`
			Type      string `json:"type"`
			Title     string `json:"title"`
			Username  string `json:"username"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
		} `json:"result"`
	}
	if err := f.doJSON(ctx, http.MethodGet, reqURL.String(), "", nil, &resp); err != nil {
		return Info{}, err
	}
	if !resp.OK {
		return Info{}, fmt.Errorf("telegram getChat failed: %s", strings.TrimSpace(resp.Description))
	}
	name := firstNonEmpty(resp.Result.Title, resp.Result.Username, strings.TrimSpace(strings.Join([]string{resp.Result.FirstName, resp.Result.LastName}, " ")))
	return Info{
		ChatID:   chatID,
		Platform: "telegram",
		Type:     strings.TrimSpace(resp.Result.Type),
		Name:     name,
	}, nil
}

func (f *Fetcher) fetchSlack(ctx context.Context, chatID string) (Info, error) {
	if f == nil {
		return Info{}, fmt.Errorf("slack bot token is required")
	}
	botToken, baseURL := f.slackBotToken, f.slackBaseURL
	if f.slackStateDir != "" {
		// The Slack plugin's settings may have been saved since this fetcher was made.
		ownToken, ownBaseURL := slacklegacy.OwnSendCredentials(f.slackStateDir)
		if ownToken != "" {
			botToken = ownToken
		}
		if ownBaseURL != "" {
			baseURL = baseURLOrDefault(ownBaseURL, defaultSlackBaseURL)
		}
	}
	if botToken == "" {
		return Info{}, fmt.Errorf("slack bot token is required")
	}
	_, channelID, _, err := refid.ParseSlackChatIDHint(chatID)
	if err != nil {
		return Info{}, err
	}
	reqURL, err := url.Parse(joinURL(baseURL, "/conversations.info"))
	if err != nil {
		return Info{}, err
	}
	q := reqURL.Query()
	q.Set("channel", channelID)
	reqURL.RawQuery = q.Encode()
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Channel struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			User      string `json:"user"`
			IsChannel bool   `json:"is_channel"`
			IsGroup   bool   `json:"is_group"`
			IsIM      bool   `json:"is_im"`
			IsMPIM    bool   `json:"is_mpim"`
		} `json:"channel"`
	}
	if err := f.doJSON(ctx, http.MethodGet, reqURL.String(), "Bearer "+botToken, nil, &resp); err != nil {
		return Info{}, err
	}
	if !resp.OK {
		return Info{}, fmt.Errorf("slack conversations.info failed: %s", strings.TrimSpace(resp.Error))
	}
	name := strings.TrimSpace(resp.Channel.Name)
	if resp.Channel.IsIM && strings.TrimSpace(resp.Channel.User) != "" {
		userURL, err := url.Parse(joinURL(baseURL, "/users.info"))
		if err != nil {
			return Info{}, err
		}
		query := userURL.Query()
		query.Set("user", strings.TrimSpace(resp.Channel.User))
		userURL.RawQuery = query.Encode()
		var userResp struct {
			OK   bool `json:"ok"`
			User struct {
				Name     string `json:"name"`
				RealName string `json:"real_name"`
				Profile  struct {
					DisplayName string `json:"display_name"`
					RealName    string `json:"real_name"`
				} `json:"profile"`
			} `json:"user"`
		}
		if err := f.doJSON(ctx, http.MethodGet, userURL.String(), "Bearer "+botToken, nil, &userResp); err == nil && userResp.OK {
			for _, candidate := range []string{userResp.User.Profile.DisplayName, userResp.User.Profile.RealName, userResp.User.RealName, userResp.User.Name} {
				if candidate = strings.TrimSpace(candidate); candidate != "" {
					name = candidate
					break
				}
			}
		}
	}
	if name == "" {
		name = chatID
	}
	return Info{
		ChatID:   chatID,
		Platform: "slack",
		Type:     slackChatType(resp.Channel.IsIM, resp.Channel.IsMPIM, resp.Channel.IsGroup),
		Name:     name,
	}, nil
}

func (f *Fetcher) fetchLine(ctx context.Context, chatID string) (Info, error) {
	if f == nil {
		return Info{}, fmt.Errorf("line channel access token is required")
	}
	token, baseURL := f.lineChannelToken, f.lineBaseURL
	if f.lineStateDir != "" {
		// The LINE plugin's settings may have been saved since this fetcher was made.
		ownToken, ownBaseURL := linelegacy.OwnSendCredentials(f.lineStateDir)
		if ownToken != "" {
			token = ownToken
		}
		if ownBaseURL != "" {
			baseURL = baseURLOrDefault(ownBaseURL, defaultLineBaseURL)
		}
	}
	if token == "" {
		return Info{}, fmt.Errorf("line channel access token is required")
	}
	lineID, _, err := refid.ParseLineChatIDHint(chatID)
	if err != nil {
		return Info{}, err
	}
	if strings.HasPrefix(strings.ToUpper(lineID), "R") {
		return Info{}, fmt.Errorf("line room summary is not supported: %s", chatID)
	}
	if !strings.HasPrefix(strings.ToUpper(lineID), "C") {
		return Info{}, fmt.Errorf("line group chat_id is required: %s", chatID)
	}
	var resp struct {
		GroupID   string `json:"groupId"`
		GroupName string `json:"groupName"`
	}
	reqURL := joinURL(baseURL, "/v2/bot/group/"+url.PathEscape(lineID)+"/summary")
	if err := f.doJSON(ctx, http.MethodGet, reqURL, "Bearer "+token, nil, &resp); err != nil {
		return Info{}, err
	}
	return Info{
		ChatID:   chatID,
		Platform: "line",
		Type:     "group",
		Name:     strings.TrimSpace(resp.GroupName),
	}, nil
}

func (f *Fetcher) fetchLark(ctx context.Context, chatID string) (Info, error) {
	if f == nil || f.larkTokenClient == nil {
		return Info{}, fmt.Errorf("lark token client is required")
	}
	larkID, _, err := refid.ParseLarkChatIDHint(chatID)
	if err != nil {
		return Info{}, err
	}
	tokenClient, larkBaseURL := f.larkAccess()
	token, err := tokenClient.Token(ctx)
	if err != nil {
		return Info{}, err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ChatID   string `json:"chat_id"`
			Name     string `json:"name"`
			ChatType string `json:"chat_type"`
		} `json:"data"`
	}
	reqURL := joinURL(larkBaseURL, "/im/v1/chats/"+url.PathEscape(larkID))
	if err := f.doJSON(ctx, http.MethodGet, reqURL, "Bearer "+token, nil, &resp); err != nil {
		return Info{}, err
	}
	if resp.Code != 0 {
		return Info{}, fmt.Errorf("lark chat get failed: %s", strings.TrimSpace(resp.Msg))
	}
	return Info{
		ChatID:   chatID,
		Platform: "lark",
		Type:     strings.TrimSpace(resp.Data.ChatType),
		Name:     strings.TrimSpace(resp.Data.Name),
	}, nil
}

func (f *Fetcher) doJSON(ctx context.Context, method string, reqURL string, auth string, body []byte, out any) error {
	if f == nil || f.client == nil {
		return fmt.Errorf("http client is required")
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth = strings.TrimSpace(auth); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := telegramapi.Do(f.client, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("chat profile fetch failed: %s", resp.Status)
	}
	dec := json.NewDecoder(resp.Body)
	if err := dec.Decode(out); err != nil {
		return err
	}
	return nil
}

func baseURLOrDefault(raw string, fallback string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return fallback
	}
	return raw
}

func joinURL(baseURL string, path string) string {
	return strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(path, "/")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func slackChatType(isIM bool, isMPIM bool, isGroup bool) string {
	switch {
	case isIM:
		return "im"
	case isMPIM:
		return "mpim"
	case isGroup:
		return "private_channel"
	default:
		return "channel"
	}
}
