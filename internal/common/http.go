package common

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

/*


var (
	// Transient statuses worth retrying.
	retryableStatus = map[int]bool{
		429: true, // rate-limited
		502: true,
		503: true,
		504: true,
	}
)


func HTTPSESSION(urlStr string, headers map[string]string, target interface{}) error {
	u, err := url.Parse(urlStr)
	if err != nil {
		return fmt.Errorf("bad url: %w", err)
	}

	// Transport with sensible timeouts.
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment, // honors HTTP_PROXY/HTTPS_PROXY/NO_PROXY
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	// Auto-bypass proxy for localhost to avoid Tor/Privoxy failures.
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		tr.Proxy = nil
	}

	client := &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second, // safety net
	}

	// Build request
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}

	// Default headers for JSON
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "explorer-backend/1.0 (+golang)")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// Retry loop
	var lastErr error
	backoff := 300 * time.Millisecond
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := client.Do(req)
		if err != nil {
			// Network/transient error; retry a couple times.
			if isNetErrorRetryable(err) && attempt < 2 {
				time.Sleep(backoff)
				backoff *= 2
				lastErr = err
				continue
			}
			return fmt.Errorf("http request failed: %w", err)
		}

		// Ensure body is closed
		body := resp.Body
		defer body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			// Retry on known transient status codes
			buf, _ := io.ReadAll(io.LimitReader(body, 1024))
			if retryableStatus[resp.StatusCode] && attempt < 2 {
				time.Sleep(backoff)
				backoff *= 2
				lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(buf)))
				continue
			}
			return fmt.Errorf("unexpected HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(buf)))
		}

		// Decode JSON; include small snippet on decode error for debugging HTML/error pages
		dec := json.NewDecoder(body)
		if err := dec.Decode(target); err != nil {
			snippet := ""
			if b, _ := io.ReadAll(io.LimitReader(body, 256)); len(b) > 0 {
				snippet = string(b)
			}
			return fmt.Errorf("json decode error: %w (body tail: %q)", err, snippet)
		}
		return nil // success
	}

	// Exhausted retries
	if lastErr != nil {
		return lastErr
	}
	return errors.New("request failed after retries")
}

// Treat temporary/timeout errors as retryable.
func isNetErrorRetryable(err error) bool {
	var nerr net.Error
	if errors.As(err, &nerr) {
		return nerr.Timeout() || nerr.Temporary()
	}
	// Some URL errors wrap dial/tls issues.
	var uerr *url.Error
	if errors.As(err, &uerr) {
		if ne, ok := uerr.Err.(net.Error); ok {
			return ne.Timeout() || ne.Temporary()
		}
	}
	return false
}
*/

func HTTPSESSION(url string, headers map[string]string, target interface{}) error {
	client := &http.Client{Timeout: 12 * time.Second}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}

	// Apply headers
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("unexpected HTTP %d: %s", resp.StatusCode, string(body))
	}

	// Decode JSON
	return json.NewDecoder(resp.Body).Decode(target)
}
