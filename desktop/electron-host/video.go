package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"time"

	"reasonix/internal/tool/builtin"
)

type frameService struct {
	endpoint string
	token    string
	client   *http.Client
}

func registerFrameService(origin, token string) {
	if origin == "" || token == "" {
		return
	}
	s := frameService{origin + "/video-frame", token, &http.Client{
		Timeout: 22 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	builtin.SetVideoReader(s.open)
}

func (s frameService) request(ctx context.Context, args map[string]any) (io.ReadCloser, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("desktop video reader could not %s (HTTP %d). Check video format, codec and access", args["action"], res.StatusCode)
	}
	return res.Body, nil
}

func (s frameService) open(ctx context.Context, path string) (*builtin.VideoReader, error) {
	body, err := s.request(ctx, map[string]any{"action": "open", "path": path})
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var info struct {
		ID            string
		Width, Height int
		Duration      float64
	}
	if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&info); err != nil {
		return nil, err
	}
	if info.ID == "" {
		return nil, fmt.Errorf("missing desktop video session")
	}
	return &builtin.VideoReader{
		Size: image.Pt(info.Width, info.Height), Duration: info.Duration,
		Close: func() {
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			rc, err := s.request(closeCtx, map[string]any{"action": "close", "id": info.ID})
			if err == nil {
				rc.Close()
			}
		},
		Frame: func(ctx context.Context, t float64, crop image.Rectangle, size image.Point) (image.Image, error) {
			rc, err := s.request(ctx, map[string]any{"action": "frame", "id": info.ID, "second": t,
				"crop": [4]int{crop.Min.X, crop.Min.Y, crop.Dx(), crop.Dy()}, "width": size.X, "height": size.Y})
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return png.Decode(io.LimitReader(rc, 70<<20))
		},
	}, nil
}
