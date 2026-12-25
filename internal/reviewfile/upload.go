package reviewfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ErrNoImageStore is a claudio-server from before images: it has no upload route.
var ErrNoImageStore = errors.New("this claudio-server cannot store images yet; update it")

// Upload sends each file with PUT /api/review-images/{sha256}, which is harmless to repeat.
// A file whose upload fails with a network error or a 5xx answer is sent again, after a delay
// that doubles up to maxBackoff, until ctx ends.
func Upload(ctx context.Context, hc *http.Client, baseURL string, files []ImageFile, maxBackoff time.Duration) error {
	for _, f := range files {
		backoff := min(time.Second, maxBackoff)
		for {
			retry, err := putImage(ctx, hc, baseURL, f)
			if err == nil {
				break
			}
			if errors.Is(err, ErrNoImageStore) {
				return err
			}
			if !retry {
				return fmt.Errorf("upload %s: %w", f.Ref, err)
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("upload %s: %w (last error: %v)", f.Ref, ctx.Err(), err)
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, maxBackoff)
		}
	}
	return nil
}

// putImage makes one attempt; retry says that another one could succeed.
func putImage(ctx context.Context, hc *http.Client, baseURL string, f ImageFile) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		strings.TrimRight(baseURL, "/")+"/api/review-images/"+f.SHA256, bytes.NewReader(f.Data))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := hc.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return true, err
	}
	switch {
	case resp.StatusCode/100 == 2:
		return false, nil
	case resp.StatusCode == http.StatusNotFound:
		return false, ErrNoImageStore
	}
	return resp.StatusCode >= 500, fmt.Errorf("%d %s", resp.StatusCode, strings.TrimSpace(string(body)))
}
