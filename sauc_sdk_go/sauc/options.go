package sauc

import (
	"errors"
	"strings"
	"time"
)

// options 与 Python AsrWebSocketClient 的入参一一对应（默认值也一致）。
// 加密相关（is_secure / aicc_config / JSC）不在本 SDK，由 proxy 承担。
type options struct {
	// 连接与鉴权
	baseURL  string // 对应 Python base_url
	apiKey   string // 对应 Python api_key
	endpoint string // 对应 Python endpoint，兼作 X-Api-Resource-Id

	// 识别请求参数。指针类型：nil = 不发送（对齐 Python 默认 None）。
	modelName            *string
	enableNonstream      *bool
	enableItn            *bool
	enablePunc           *bool
	enableDdc            *bool
	showUtterances       *bool
	resultType           *string
	enableAccelerateText *bool
	vadSegmentDuration   *int

	// 首包 JSON 顶层覆盖（对应 Python full_client_request_overrides）。
	fullClientRequestOverrides map[string]any

	// 额外连接头（对应 Python extra_headers）。
	extraHeaders map[string]string

	// 流控与超时
	segmentDuration time.Duration // 对应 segment_duration（ms），默认 200
	connectTimeout  time.Duration // 对应 connect_timeout，默认 10s
	receiveTimeout  time.Duration // 对应 receive_timeout，默认 1s
	finalWait       time.Duration // 对应 final_wait_seconds，默认 15s

	asrSuffix string // 对应 asr_suffix，默认 /sauc/bigmodel_async
}

// defaultOptions 对齐 Python AsrWebSocketClient.__init__ 的默认值。
func defaultOptions() options {
	return options{
		segmentDuration:            200 * time.Millisecond,
		connectTimeout:             10 * time.Second,
		receiveTimeout:             1 * time.Second,
		finalWait:                  15 * time.Second,
		asrSuffix:                  "/sauc/bigmodel_async",
		fullClientRequestOverrides: map[string]any{},
		extraHeaders:               map[string]string{},
	}
}

// validate 对齐 Python execute() 的入参校验。
func (o options) validate() error {
	if o.baseURL == "" {
		return errors.New("sauc: base_url is required (use WithBaseURL)")
	}
	if !strings.HasPrefix(o.baseURL, "wss://") && !strings.HasPrefix(o.baseURL, "ws://") {
		return errors.New("sauc: base_url must start with wss:// or ws://")
	}
	if o.endpoint == "" {
		return errors.New("sauc: endpoint is required (use WithEndpoint)")
	}
	if o.apiKey == "" {
		return errors.New("sauc: api_key is required (use WithAPIKey)")
	}
	return nil
}

// processBaseURL 对齐 Python __init__：https/http → wss，并补 asr_suffix。
func processBaseURL(base, suffix string) string {
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "wss://" + strings.TrimPrefix(base, "http://")
	}
	if !strings.HasSuffix(base, suffix) {
		base += suffix
	}
	return base
}

// Option 配置项，采用函数选项模式。
type Option func(*options)

// WithBaseURL 设置网关地址（对应 base_url）。可不带 asr_suffix，会自动补。
func WithBaseURL(u string) Option { return func(o *options) { o.baseURL = u } }

// WithAPIKey 设置 api_key（对应 api_key）。
func WithAPIKey(k string) Option { return func(o *options) { o.apiKey = k } }

// WithEndpoint 设置 endpoint（对应 endpoint，兼作 X-Api-Resource-Id）。
func WithEndpoint(e string) Option { return func(o *options) { o.endpoint = e } }

// WithModelName 设置模型名（默认走协议默认体里的 "bigmodel"）。
func WithModelName(m string) Option { return func(o *options) { o.modelName = &m } }

// WithEnableNonstream 设置 enable_nonstream。
func WithEnableNonstream(b bool) Option { return func(o *options) { o.enableNonstream = &b } }

// WithEnableItn 设置 enable_itn（逆文本归一化）。
func WithEnableItn(b bool) Option { return func(o *options) { o.enableItn = &b } }

// WithEnablePunc 设置 enable_punc（标点）。
func WithEnablePunc(b bool) Option { return func(o *options) { o.enablePunc = &b } }

// WithEnableDdc 设置 enable_ddc。
func WithEnableDdc(b bool) Option { return func(o *options) { o.enableDdc = &b } }

// WithShowUtterances 设置 show_utterances（逐词时间戳）。
func WithShowUtterances(b bool) Option { return func(o *options) { o.showUtterances = &b } }

// WithResultType 设置 result_type。
func WithResultType(s string) Option { return func(o *options) { o.resultType = &s } }

// WithEnableAccelerateText 设置 enable_accelerate_text。
func WithEnableAccelerateText(b bool) Option { return func(o *options) { o.enableAccelerateText = &b } }

// WithVadSegmentDuration 设置 vad_segment_duration。
func WithVadSegmentDuration(n int) Option { return func(o *options) { o.vadSegmentDuration = &n } }

// WithFullClientRequestOverrides 覆盖首包 JSON 顶层字段（对应 full_client_request_overrides）。
func WithFullClientRequestOverrides(m map[string]any) Option {
	return func(o *options) { o.fullClientRequestOverrides = m }
}

// WithExtraHeader 追加自定义连接头，覆盖同名默认头（对应 extra_headers）。
func WithExtraHeader(key, value string) Option {
	return func(o *options) {
		if o.extraHeaders == nil {
			o.extraHeaders = map[string]string{}
		}
		o.extraHeaders[key] = value
	}
}

// WithSegmentDuration 设置每包音频时长（对应 segment_duration），默认 200ms。
func WithSegmentDuration(d time.Duration) Option { return func(o *options) { o.segmentDuration = d } }

// WithConnectTimeout 设置 WebSocket 握手超时（对应 connect_timeout），默认 10s。
func WithConnectTimeout(d time.Duration) Option { return func(o *options) { o.connectTimeout = d } }

// WithReceiveTimeout 设置发送中的读超时（对应 receive_timeout），默认 1s。
func WithReceiveTimeout(d time.Duration) Option { return func(o *options) { o.receiveTimeout = d } }

// WithFinalWait 设置发完音频后等待末包的超时（对应 final_wait_seconds），默认 15s。
func WithFinalWait(d time.Duration) Option { return func(o *options) { o.finalWait = d } }

// WithAsrSuffix 设置地址后缀（对应 asr_suffix），默认 /sauc/bigmodel_async。
func WithAsrSuffix(s string) Option { return func(o *options) { o.asrSuffix = s } }
