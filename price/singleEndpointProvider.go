package price

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

var _ Provider = (*SingleEndpointProvider)(nil)

// SingleEndpointProvider serves the prices periodically loaded from a single url
type SingleEndpointProvider struct {
	client *http.Client
	list   map[string]string
	mtx    sync.RWMutex
}

func NewSingleEndpointProvider(client *http.Client) *SingleEndpointProvider {
	return &SingleEndpointProvider{client: client}
}

// Update reloads the prices from the url every interval until the context is done
func (p *SingleEndpointProvider) Update(ctx context.Context, url string, interval time.Duration) error {
	source := NewProvider(p.client, url)

	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			res, err := source.GetRawData(ctx)
			if errors.Is(err, context.Canceled) {
				return nil
			}
			if err != nil {
				return err
			}

			p.mtx.Lock()
			p.list = res
			p.mtx.Unlock()
		}
	}
}

func (p *SingleEndpointProvider) GetRawData(context.Context) (map[string]string, error) {
	p.mtx.RLock()
	defer p.mtx.RUnlock()

	if p.list == nil {
		return nil, errors.New("data not initialized yet")
	}
	return p.list, nil
}
