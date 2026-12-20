package glance

type pageStatusSources map[string][]*widgetBase

func collectPageStatusSources(pages []*page) pageStatusSources {
	sources := make(pageStatusSources)

	for _, p := range pages {
		if p == nil || !p.PropagateDegradedStatus {
			continue
		}

		all := append(widgets(nil), p.HeadWidgets...)
		for _, column := range p.Columns {
			all = append(all, column.Widgets...)
		}
		all = append(all, p.BottomWidgets...)

		sources[p.Slug] = nil
		for _, candidate := range collectRefreshWidgets(all) {
			if base, ok := widgetBaseOf(candidate); ok {
				sources[p.Slug] = append(sources[p.Slug], base)
			}
		}
	}

	return sources
}

func (sources pageStatusSources) snapshot() map[string]bool {
	statuses := make(map[string]bool, len(sources))

	for slug, bases := range sources {
		statuses[slug] = false

		for _, base := range bases {
			base.refreshTelemetryMu.Lock()
			degraded := base.pageDegraded
			base.refreshTelemetryMu.Unlock()

			if degraded {
				statuses[slug] = true
				break
			}
		}
	}

	return statuses
}

func (sources pageStatusSources) widgetIDs() map[uint64]struct{} {
	ids := make(map[uint64]struct{})

	for _, bases := range sources {
		for _, base := range bases {
			ids[base.ID] = struct{}{}
		}
	}

	return ids
}

func (a *application) authorizedPageStatusSources(session authenticatedSession, dashboardSlug string) pageStatusSources {
	if dashboardSlug == "" {
		if a.defaultDashboard != nil {
			return collectPageStatusSources(a.authorization.authorizedPages(
				session.AuthorizationIdentity, a.defaultDashboard,
			))
		}

		// Match the existing navigation rules for configurations without
		// a Default dashboard. Guests may not enter this fallback.
		if session.Method == authMethodGuest {
			return nil
		}

		return collectPageStatusSources(pagePointers(a.Config.Pages))
	}

	dashboard := a.slugToDashboard[dashboardSlug]
	return collectPageStatusSources(a.authorization.authorizedPages(
		session.AuthorizationIdentity, dashboard,
	))
}
