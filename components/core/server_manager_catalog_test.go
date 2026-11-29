package main

import "testing"

func TestServerManagerInstalledOnlyCatalog(t *testing.T) {
	pkg := "routerforge-server-manager"
	service := "/opt/etc/init.d/S99routerforge-server-manager"
	exists := func(p string) bool { return p == service }
	absent := buildCatalog(map[string]string{}, map[string]bool{pkg: true}, exists)
	if findCatalogItem(&absent, "server-manager", "module") != nil {
		t.Fatal("service alone advertised an unpublished package")
	}
	for _, running := range []bool{false, true} {
		c := buildCatalog(map[string]string{pkg: "0.0.0~w4.2.local"}, map[string]bool{pkg: running}, exists)
		item := findCatalogItem(&c, "server-manager", "module")
		if item == nil || !item.Installed || !item.LifecycleManaged || item.Service != service || item.ServiceRunning != running || item.Version != "0.0.0~w4.2.local" {
			t.Fatalf("invalid installed catalogue item: %+v", item)
		}
		actions := deriveCatalogActions(*item)
		if actions.Install || actions.Update || actions.Remove {
			t.Fatal("unpublished package action exposed")
		}
	}
	c := buildCatalog(map[string]string{pkg: "0.0.0~w4.2.local"}, map[string]bool{}, func(p string) bool { return p == service || p == moduleLifecycleDisabledMarker("server-manager") })
	item := findCatalogItem(&c, "server-manager", "module")
	if item == nil || !item.Disabled || item.Enabled {
		t.Fatal("disabled marker not respected")
	}
	spec, ok := moduleLifecycleSpecFor("server-manager")
	if !ok || len(spec.EnableMarkers) != 1 || spec.EnableMarkers[0] != "/opt/etc/routerforge/server-manager.enabled" {
		t.Fatal("incorrect opt-in marker")
	}
}
