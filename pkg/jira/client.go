package jira

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cloudflare/cloudflared/token"
	"github.com/rs/zerolog"
)

const (
	// RFC3339 is jira datetime format.
	RFC3339 = "2006-01-02T15:04:05-0700"
	// RFC3339MilliLayout is jira datetime format with milliseconds.
	RFC3339MilliLayout = "2006-01-02T15:04:05.000-0700"

	// InstallationTypeCloud represents Jira cloud server.
	InstallationTypeCloud = "Cloud"
	// InstallationTypeLocal represents on-premise Jira servers.
	InstallationTypeLocal = "Local"

	baseURLv3 = "/rest/api/3"
	baseURLv2 = "/rest/api/2"
	baseURLv1 = "/rest/agile/1.0"

	apiVersion2 = "v2"
	apiVersion3 = "v3"
)

var (
	// ErrNoResult denotes no results.
	ErrNoResult = fmt.Errorf("jira: no result")
	// ErrEmptyResponse denotes empty response from the server.
	ErrEmptyResponse = fmt.Errorf("jira: empty response from server")
)

// ErrUnexpectedResponse denotes response code other than the expected one.
type ErrUnexpectedResponse struct {
	Body       Errors
	Status     string
	StatusCode int
}

func (e *ErrUnexpectedResponse) Error() string {
	return e.Body.String()
}

// ErrMultipleFailed represents a grouped error, usually when
// multiple request fails when running them in a loop.
type ErrMultipleFailed struct {
	Msg string
}

func (e *ErrMultipleFailed) Error() string {
	return e.Msg
}

// Errors is a jira error type.
type Errors struct {
	Errors          map[string]string
	ErrorMessages   []string
	WarningMessages []string
}

func (e Errors) String() string {
	var out strings.Builder

	if len(e.ErrorMessages) > 0 || len(e.Errors) > 0 {
		out.WriteString("\nError:\n")
		for _, v := range e.ErrorMessages {
			fmt.Fprintf(&out, "  - %s\n", v)
		}
		for k, v := range e.Errors {
			fmt.Fprintf(&out, "  - %s: %s\n", k, v)
		}
	}

	if len(e.WarningMessages) > 0 {
		out.WriteString("\nWarning:\n")
		for _, v := range e.WarningMessages {
			fmt.Fprintf(&out, "  - %s\n", v)
		}
	}

	return out.String()
}

// Header is a key, value pair for request headers.
type Header map[string]string

// MTLSConfig is MTLS authtype specific config.
type MTLSConfig struct {
	CaCert     string
	ClientCert string
	ClientKey  string
}

// Config is a jira config.
type Config struct {
	Server     string
	Login      string
	APIToken   string
	AuthType   *AuthType
	Insecure   *bool
	Debug      bool
	MTLSConfig MTLSConfig
}

// Client is a jira client.
type Client struct {
	transport       http.RoundTripper
	insecure        bool
	server          string
	login           string
	authType        *AuthType
	token           string
	timeout         time.Duration
	connectTimeout  time.Duration
	responseTimeout time.Duration
	debug           bool
}

// ClientFunc decorates option for client.
type ClientFunc func(*Client)

// NewClient instantiates new jira client.
func NewClient(c Config, opts ...ClientFunc) *Client {
	client := Client{
		server:   strings.TrimSuffix(c.Server, "/"),
		login:    c.Login,
		token:    c.APIToken,
		authType: c.AuthType,
		debug:    c.Debug,
	}

	for _, opt := range opts {
		opt(&client)
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: client.insecure,
		},
		DialContext: (&net.Dialer{
			Timeout: client.connectTimeout,
		}).DialContext,
		TLSHandshakeTimeout:   client.connectTimeout,
		ResponseHeaderTimeout: client.responseTimeout,
	}

	if c.AuthType != nil && *c.AuthType == AuthTypeMTLS {
		// Create a CA certificate pool and add cert.pem to it.
		caCert, err := os.ReadFile(c.MTLSConfig.CaCert)
		if err != nil {
			log.Fatalf("%s, %s", err, c.MTLSConfig.CaCert)
		}
		caCertPool := x509.NewCertPool()
		caCertPool.AppendCertsFromPEM(caCert)

		// Read the key pair to create the certificate.
		cert, err := tls.LoadX509KeyPair(c.MTLSConfig.ClientCert, c.MTLSConfig.ClientKey)
		if err != nil {
			log.Fatal(err)
		}

		// Add the MTLS specific configuration.
		transport.TLSClientConfig.RootCAs = caCertPool
		transport.TLSClientConfig.Certificates = []tls.Certificate{cert}
		transport.TLSClientConfig.Renegotiation = tls.RenegotiateFreelyAsClient
	}

	if c.AuthType != nil && *c.AuthType == AuthTypeCFAccess {
		token.Init("jira-cli")
		tempAccessURL, err := url.Parse(c.Server)
		if err != nil {
			log.Fatalf("failed to parse server URL: %v", err)
		}
		appInfo, err := token.GetAppInfo(tempAccessURL)
		if err != nil {
			log.Fatalf("failed to get cloudflared app info: %v", err)
		}
		logger := zerolog.New(os.Stderr)
		tok, err := token.FetchToken(tempAccessURL, appInfo, false, false, &logger)
		if err != nil {
			log.Fatalf("failed to fetch cloudflared token: %v", err)
		}
		client.transport = NewCFAccessRoundTripper(tok, transport)
	} else {
		client.transport = transport
	}

	return &client
}

type cfAccessRoundTripper struct {
	token string
	rt    http.RoundTripper
}

// NewCFAccessRoundTripper creates a round tripper that fetches and adds Cf-Access-Tokens to all requests.
func NewCFAccessRoundTripper(tok string, rt http.RoundTripper) *cfAccessRoundTripper {
	return &cfAccessRoundTripper{tok, rt}
}

const cfAccessHeader = "Cf-Access-Token"

func (rt *cfAccessRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set(cfAccessHeader, rt.token)
	return rt.rt.RoundTrip(req)
}

// WithTimeout is a functional opt to limit the time allowed for a request to
// complete, including waiting for and reading the server's response.
func WithTimeout(to time.Duration) ClientFunc {
	return func(c *Client) {
		c.timeout = to
	}
}

// WithConnectTimeout is a functional opt to limit the maximum time allowed to
// establish a connection, including the TLS handshake.
func WithConnectTimeout(to time.Duration) ClientFunc {
	return func(c *Client) {
		c.connectTimeout = to
	}
}

// WithResponseTimeout is a functional opt to limit the time spent waiting
// for the server to start responding once the request has been sent.
func WithResponseTimeout(to time.Duration) ClientFunc {
	return func(c *Client) {
		c.responseTimeout = to
	}
}

// WithInsecureTLS is a functional opt that allow you to skip TLS certificate verification.
func WithInsecureTLS(ins bool) ClientFunc {
	return func(c *Client) {
		c.insecure = ins
	}
}

// Get sends GET request to v3 version of the jira api.
func (c *Client) Get(ctx context.Context, path string, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodGet, c.server+baseURLv3+path, nil, headers)
}

// RequestRaw sends an HTTP request to a full Jira endpoint path.
func (c *Client) RequestRaw(ctx context.Context, method, path string, body []byte, headers Header) (*http.Response, error) {
	parsed, err := url.Parse(path)
	if err != nil {
		return nil, fmt.Errorf("jira: invalid API path: %w", err)
	}
	if parsed.IsAbs() || parsed.Host != "" || parsed.Opaque != "" || parsed.Path == "" {
		return nil, fmt.Errorf("jira: API path must be a server-relative path")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return c.request(ctx, method, c.server+path, body, headers)
}

// GetV2 sends GET request to v2 version of the jira api.
func (c *Client) GetV2(ctx context.Context, path string, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodGet, c.server+baseURLv2+path, nil, headers)
}

// GetV1 sends get request to v1 version of the jira api.
func (c *Client) GetV1(ctx context.Context, path string, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodGet, c.server+baseURLv1+path, nil, headers)
}

// Post sends POST request to v3 version of the jira api.
func (c *Client) Post(ctx context.Context, path string, body []byte, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodPost, c.server+baseURLv3+path, body, headers)
}

// PostV2 sends POST request to v2 version of the jira api.
func (c *Client) PostV2(ctx context.Context, path string, body []byte, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodPost, c.server+baseURLv2+path, body, headers)
}

// PostV1 sends POST request to v1 version of the jira api.
func (c *Client) PostV1(ctx context.Context, path string, body []byte, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodPost, c.server+baseURLv1+path, body, headers)
}

// Put sends PUT request to v3 version of the jira api.
func (c *Client) Put(ctx context.Context, path string, body []byte, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodPut, c.server+baseURLv3+path, body, headers)
}

// PutV2 sends PUT request to v2 version of the jira api.
func (c *Client) PutV2(ctx context.Context, path string, body []byte, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodPut, c.server+baseURLv2+path, body, headers)
}

// PutV1 sends PUT request to v1 version of the jira api.
func (c *Client) PutV1(ctx context.Context, path string, body []byte, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodPut, c.server+baseURLv1+path, body, headers)
}

// Delete sends DELETE request to v3 version of the jira api.
func (c *Client) Delete(ctx context.Context, path string, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodDelete, c.server+baseURLv3+path, nil, headers)
}

// DeleteV2 sends DELETE request to v2 version of the jira api.
func (c *Client) DeleteV2(ctx context.Context, path string, headers Header) (*http.Response, error) {
	return c.request(ctx, http.MethodDelete, c.server+baseURLv2+path, nil, headers)
}

func (c *Client) request(ctx context.Context, method, endpoint string, body []byte, headers Header) (*http.Response, error) {
	req, err := c.newRequest(method, endpoint, body, headers)
	if err != nil {
		return nil, err
	}

	c.setAuth(req)
	return c.doRequest(ctx, req)
}

func (c *Client) requestUnauthenticated(ctx context.Context, method, endpoint string) (*http.Response, error) {
	req, err := c.newRequest(method, endpoint, nil, nil)
	if err != nil {
		return nil, err
	}
	return c.doRequest(ctx, req)
}

func (c *Client) newRequest(method, endpoint string, body []byte, headers Header) (*http.Request, error) {
	req, err := http.NewRequest(method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

func (c *Client) setAuth(req *http.Request) {
	if len(req.Header.Values("Authorization")) > 0 {
		return
	}

	// Set default auth type to `basic`.
	if c.authType == nil {
		basic := AuthTypeBasic
		c.authType = &basic
	}

	// When need to compare using `String()` here, it is used to handle cases where the
	// authentication type might be empty, ensuring it defaults to the appropriate value.
	switch c.authType.String() {
	case string(AuthTypeMTLS):
		if c.token != "" {
			req.Header.Add("Authorization", "Bearer "+c.token)
		}
	case string(AuthTypeBearer):
		req.Header.Add("Authorization", "Bearer "+c.token)
	case string(AuthTypeBasic):
		req.SetBasicAuth(c.login, c.token)
	}
}

func (c *Client) doRequest(ctx context.Context, req *http.Request) (*http.Response, error) {
	var res *http.Response

	defer func() {
		if c.debug {
			dump(req, res)
		}
	}()

	httpClient := &http.Client{
		Transport: c.transport,
		Timeout:   c.timeout,
	}
	return httpClient.Do(req.WithContext(ctx))
}

// redactedValue is used to replace sensitive header values in debug output.
const redactedValue = "[REDACTED]"

// sensitiveHeaders lists headers whose values must be redacted in debug output.
var sensitiveHeaders = []string{"Authorization"}

func dump(req *http.Request, res *http.Response) {
	// Clone headers so we never mutate the original request.
	origHeader := req.Header
	req.Header = origHeader.Clone()

	for _, h := range sensitiveHeaders {
		if req.Header.Get(h) != "" {
			req.Header.Set(h, redactedValue)
		}
	}

	reqDump, _ := httputil.DumpRequest(req, true)

	// Restore the original headers.
	req.Header = origHeader

	prettyPrintDump("Request Details", reqDump)

	if res != nil {
		respDump, _ := httputil.DumpResponse(res, false)
		prettyPrintDump("Response Details", respDump)
	}
}

func prettyPrintDump(heading string, data []byte) {
	const separatorWidth = 60

	fmt.Printf("\n\n%s", strings.ToUpper(heading))
	fmt.Printf("\n%s\n\n", strings.Repeat("-", separatorWidth))
	fmt.Print(string(data))
}

func formatUnexpectedResponse(res *http.Response) *ErrUnexpectedResponse {
	var b Errors

	// We don't care about decoding error here.
	_ = json.NewDecoder(res.Body).Decode(&b)

	return &ErrUnexpectedResponse{
		Body:       b,
		Status:     res.Status,
		StatusCode: res.StatusCode,
	}
}
