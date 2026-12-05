package main

// Installed-only bridge for the diagnostic candidate; no release or package
// actions are advertised until the regular registry/channel matrix is wired.
func serverManagerLocalCatalogItem() catalogItem {
	return catalogItem{
		ID: "server-manager", Kind: "module", Name: "RouterForge Server Module", Category: "Monitoring",
		Description: "Опциональный каталог инфраструктуры и мониторинг доступности.",
		Source:      "routerforge-official", Managed: true, PackageAuthoritative: true,
		Detection:     catalogDetection{Packages: []string{"routerforge-server-manager"}, Services: []string{"/opt/etc/init.d/S99routerforge-server-manager"}},
		ProcessNames:  []string{"routerforge-server-manager"},
		Publisher:     catalogPublisher{ID: "routerforge", Name: "RouterForge"},
		Trust:         catalogTrust{Status: "official", ReviewedBy: "routerforge"},
		Compatibility: catalogCompatibility{Status: "requirements", Hints: []string{"RouterForge Core", "Entware", "RouterForge Dev / Beta"}},
		Install:       catalogInstallPlan{Method: "manual", PreviewOnly: true},
		Update:        catalogInstallPlan{Method: "manual", PreviewOnly: true},
		Remove:        catalogInstallPlan{Method: "manual", PreviewOnly: true},
		Capabilities:  []string{"device-catalog-read-only", "availability-monitoring"},
	}
}
