//go:build linux

package window

import (
	"fmt"
	"log"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

// gList is GLib's GList node.
type gList struct {
	data       uintptr
	next, prev *gList
}

// gtk holds the GTK, GDK, GLib and WebKitGTK functions the file drop uses.
// MyGo has these libraries loaded already.
var gtk struct {
	typeIsA          func(instance, gtype uintptr) bool
	containerType    func() uintptr
	webViewType      func() uintptr
	children         func(container uintptr) *gList
	listFree         func(list *gList)
	connect          func(instance uintptr, signal string, handler, data, destroy uintptr, flags int32) uint64
	stopEmission     func(instance uintptr, signal string)
	atomIntern       func(name string, onlyIfExists bool) uintptr
	listTargets      func(context uintptr) *gList
	dragSourceWidget func(context uintptr) uintptr
	dragGetData      func(widget, context, target uintptr, time uint32)
	dragFinish       func(context uintptr, success, del bool, time uint32)
	selectionData    func(sel uintptr, length *int32) *byte
	zoomLevel        func(webView uintptr) float64
}

// installFileDrop takes file drops from WebKitGTK, as src-tauri's
// install_linux_file_drop did, and sends them as EventLinuxFileDrop. Drags
// that start in Jean itself stay the page's.
func installFileDrop(win *mygo.Window) {
	mygo.RunOnMain(func() {
		if err := loadGTK(); err != nil {
			log.Printf("window: file drop: %v", err)
			return
		}
		webView := findWebView(win.NativeHandle())
		if webView == 0 {
			log.Printf("window: file drop: no web view in the window")
			return
		}
		connectFileDrop(webView)
	})
}

func loadGTK() error {
	libs := map[string]uintptr{}
	for _, names := range [][]string{
		{"libglib-2.0.so.0"}, {"libgobject-2.0.so.0"}, {"libgdk-3.so.0"}, {"libgtk-3.so.0"},
		{"libwebkit2gtk-4.1.so.0", "libwebkit2gtk-4.0.so.37"},
	} {
		var err error
		for _, name := range names {
			var h uintptr
			if h, err = purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
				libs[names[0]] = h
				break
			}
		}
		if err != nil {
			return err
		}
	}
	for _, f := range []struct {
		fn   any
		lib  string
		name string
	}{
		{&gtk.typeIsA, "libgobject-2.0.so.0", "g_type_check_instance_is_a"},
		{&gtk.connect, "libgobject-2.0.so.0", "g_signal_connect_data"},
		{&gtk.stopEmission, "libgobject-2.0.so.0", "g_signal_stop_emission_by_name"},
		{&gtk.listFree, "libglib-2.0.so.0", "g_list_free"},
		{&gtk.atomIntern, "libgdk-3.so.0", "gdk_atom_intern"},
		{&gtk.listTargets, "libgdk-3.so.0", "gdk_drag_context_list_targets"},
		{&gtk.containerType, "libgtk-3.so.0", "gtk_container_get_type"},
		{&gtk.children, "libgtk-3.so.0", "gtk_container_get_children"},
		{&gtk.dragSourceWidget, "libgtk-3.so.0", "gtk_drag_get_source_widget"},
		{&gtk.dragGetData, "libgtk-3.so.0", "gtk_drag_get_data"},
		{&gtk.dragFinish, "libgtk-3.so.0", "gtk_drag_finish"},
		{&gtk.selectionData, "libgtk-3.so.0", "gtk_selection_data_get_data_with_length"},
		{&gtk.webViewType, "libwebkit2gtk-4.1.so.0", "webkit_web_view_get_type"},
		{&gtk.zoomLevel, "libwebkit2gtk-4.1.so.0", "webkit_web_view_get_zoom_level"},
	} {
		sym, err := purego.Dlsym(libs[f.lib], f.name)
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		purego.RegisterFunc(f.fn, sym)
	}
	return nil
}

// findWebView returns the WebKitWebView in widget's tree, or 0.
func findWebView(widget uintptr) uintptr {
	if widget == 0 {
		return 0
	}
	if gtk.typeIsA(widget, gtk.webViewType()) {
		return widget
	}
	if !gtk.typeIsA(widget, gtk.containerType()) {
		return 0
	}
	children := gtk.children(widget)
	defer gtk.listFree(children)
	for n := children; n != nil; n = n.next {
		if w := findWebView(n.data); w != 0 {
			return w
		}
	}
	return 0
}

// connectFileDrop runs after MyGo's own drag-drop handler, which lets the
// drop go on. Returning true from drag-drop keeps WebKit from getting it, so
// the page neither sees an empty drop nor navigates to the file.
func connectFileDrop(webView uintptr) {
	uriList := gtk.atomIntern("text/uri-list", false)
	// The drop point of the drop whose data was asked for. Main thread only.
	var pending *[2]int32

	onDrop := purego.NewCallback(func(widget, context uintptr, x, y int32, time uint32, _ uintptr) bool {
		if gtk.dragSourceWidget(context) != 0 || !offers(context, uriList) {
			return false
		}
		pending = &[2]int32{x, y}
		gtk.dragGetData(widget, context, uriList, time)
		return true
	})
	onData := purego.NewCallback(func(widget, context uintptr, _, _ int32, sel uintptr, _, time uint32, _ uintptr) {
		at := pending
		if at == nil {
			return // data WebKit asked for while the drag moved
		}
		pending = nil
		gtk.stopEmission(widget, "drag-data-received")
		var n int32
		data := gtk.selectionData(sel, &n)
		var paths []string
		if data != nil && n > 0 {
			paths = pathsFromURIList(string(unsafe.Slice(data, n)))
		}
		gtk.dragFinish(context, len(paths) > 0, false, time)
		if len(paths) > 0 {
			broadcastValue(EventLinuxFileDrop, newFileDrop(paths, at[0], at[1], gtk.zoomLevel(widget)))
		}
	})
	gtk.connect(webView, "drag-drop", onDrop, 0, 0, 0)
	gtk.connect(webView, "drag-data-received", onData, 0, 0, 0)
}

func offers(context, target uintptr) bool {
	for n := gtk.listTargets(context); n != nil; n = n.next {
		if n.data == target {
			return true
		}
	}
	return false
}
