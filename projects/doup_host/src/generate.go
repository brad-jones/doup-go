package src

// The bindings of the plugin worlds, see ../README.md#wit-bindings. The p3 (async) worlds come from plugin.wit & the
// p2 (sync) ones from its generated twin, sync/plugin.wit. Each world shares the bindings of the interfaces it imports.
//
//go:generate rm -rf bindings
//go:generate go tool wazy-bindgen -wit ../../doup_wit/plugin.wit -world ecosystem -package ecosystem -out bindings -import github.com/brad-jones/doup-go/projects/doup_host/src/bindings
//go:generate go tool wazy-bindgen -wit ../../doup_wit/plugin.wit -world platform -package platform -out bindings -import github.com/brad-jones/doup-go/projects/doup_host/src/bindings
//go:generate go tool wazy-bindgen -wit ../../doup_wit/sync/plugin.wit -world ecosystem -package ecosystemsync -out bindings -import github.com/brad-jones/doup-go/projects/doup_host/src/bindings
//go:generate go tool wazy-bindgen -wit ../../doup_wit/sync/plugin.wit -world platform -package platformsync -out bindings -import github.com/brad-jones/doup-go/projects/doup_host/src/bindings
