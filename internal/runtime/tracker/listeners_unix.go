//go:build !windows

package tracker

import (
	"context"
	"strconv"
	"strings"

	rt "miya/internal/runtime"
	webservice "miya/internal/runtime/web"
)

func platformListeners(ctx context.Context, owned map[int]rt.Identity) ([]rt.Endpoint, error) {
	pids := make([]string, 0, len(owned))
	for pid := range owned {
		pids = append(pids, strconv.Itoa(pid))
	}
	data, err := webservice.RunLSOF(ctx, "-nP", "-a", "-p", strings.Join(pids, ","), "-iTCP", "-sTCP:LISTEN", "-F0pcfnt")
	if err != nil {
		return nil, err
	}
	return rt.ParseListeners(data, owned), nil
}
