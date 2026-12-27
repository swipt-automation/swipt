package device

import (
	"context"
	"path"
	"strings"

	"github.com/sagernet/sing/common"
	"github.com/swipt-automation/libcoredevice/apps"
)

func bundlePath(directory string) string {
	return strings.TrimPrefix(directory, "/private")
}

func appDirectory(executable string) string {
	return bundlePath(path.Dir(executable))
}

func indexApps(installed []apps.App) map[string]string {
	bundles := make(map[string]string, 2*len(installed))
	for _, app := range installed {
		bundles[app.BundleID] = app.BundleID
		if app.Path != "" {
			bundles[bundlePath(app.Path)] = app.BundleID
		}
	}
	return bundles
}

func (p *Phone) Apps(ctx context.Context) ([]apps.App, error) {
	c, ctx, done, err := p.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	list, err := c.backend.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	err = c.backend.LocalizeApps(ctx, list)
	if err != nil {
		return nil, err
	}
	common.SortBy(list, func(app apps.App) string { return strings.ToLower(app.Name) + "\x00" + app.BundleID })
	return list, nil
}

func (p *Phone) AppIcon(ctx context.Context, bundleID string) ([]byte, error) {
	c, ctx, done, err := p.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return c.backend.AppIcon(ctx, bundleID)
}
