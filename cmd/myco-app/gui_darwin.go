//go:build darwin

package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// trayIcon is the myco symbol, black on transparent: macOS tints template
// images to match light and dark menu bars.
//
//go:embed build/darwin/tray-template.png
var trayIcon []byte

// guiShell tells the page it runs in the Mac window (hidden title bar).
const guiShell = "mac"

// runGUI opens the console as a regular Mac app (Dock icon, menu bar with
// Edit so copy and paste work) plus a menu-bar icon; closing the window
// hides it, and the app keeps running until quit. setRelaunch receives how
// to quit and reopen the app (after an update put a new bundle in place).
func runGUI(h http.Handler, onLink func(string), setRelaunch func(func())) error {
	// The notch's island (made once the app exists) answers a few requests
	// of its own page; everything else goes to the app's backend.
	var isl *island
	var qp *quick
	assets := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := h
		if qp != nil {
			next = qp.handler(next)
		}
		if isl != nil {
			next = isl.handler(next)
		}
		next.ServeHTTP(w, r)
	})
	app := application.New(application.Options{
		Name:        "myco",
		Description: "Manage your myco hubs and agents",
		// Served in-process to the webview: no network port is opened.
		Assets: application.AssetOptions{Handler: assets},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})

	// Links from the pages open in the default browser.
	openURL = func(u string) error { return app.Browser.OpenURL(u) }
	openPageWindow = newPageWindows(app).show

	// A face is chosen with the system's own panel, pictures only: the web
	// view's panel for <input type=file> shows every file.
	pickImage = func() (string, error) {
		return app.Dialog.OpenFile().CanChooseFiles(true).
			AddFilter("Pictures", "*.png;*.jpg;*.jpeg;*.webp;*.gif").
			PromptForSingleSelection()
	}

	// WKWebView disables element fullscreen by default, including video in
	// embedded app pages. Use the public preference's setter (its type is internal).
	webviewPreferences := application.MacWebviewPreferences{}
	webviewPreferences.FullscreenEnabled.Set(true)
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:  "main",
		Title: "myco",
		// Opens filling the screen, as Codex and Claude do; 1200×800 is the
		// size it takes when un-maximised.
		Width:      1200,
		Height:     800,
		MinWidth:   720,
		MinHeight:  480,
		StartState: application.WindowStateMaximised,
		URL:        "/",
		// No title bar: the traffic lights float over the sidebar, and the
		// page marks its top row as the drag area (--wails-draggable).
		Mac: application.MacWindow{
			WebviewPreferences:      webviewPreferences,
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 40,
		},
	})
	// StartState alone is not always kept: Windows takes the first
	// ShowWindow as the launcher says (a shortcut's "normal window"), so it
	// is maximised once more when it first shows. After that it stays as
	// the person leaves it.
	var maximised sync.Once
	window.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
		maximised.Do(func() {
			if !window.IsMaximised() {
				window.Maximise()
			}
		})
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})
	show := func() {
		window.Show()
		window.Focus()
	}
	setFullscreen = func(on bool) {
		application.InvokeAsync(func() {
			if on && !window.IsFullscreen() {
				window.Fullscreen()
			} else if !on && window.IsFullscreen() {
				window.UnFullscreen()
			}
		})
	}
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { show() })
	// Notices: a banner for what needs the person; a click opens the App
	// where it leads.
	setUpNotices(app, func(hub, target, actor string) {
		show()
		activateApp()
		detail, _ := json.Marshal(map[string]string{"hubId": hub, "target": target, "actor": actor})
		window.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent("myco-open-notice",{detail:%s}))`, detail))
	})
	// While agents work, the notch grows to show them; a name in it opens
	// the app at that member.
	isl = newIsland(app, func(hub, agent, project string) {
		show()
		activateApp()
		detail, _ := json.Marshal(map[string]string{"hubId": hub, "agent": agent, "project": project})
		window.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent("myco-open-member",{detail:%s}))`, detail))
	})
	// ⌘⇧Space, from anywhere: the quick panel for the workspace's superagent;
	// "open the chat" (or set one up) goes on in the app.
	qp = newQuick(app, func(hub, agent string, setup bool) {
		show()
		activateApp()
		if setup {
			detail, _ := json.Marshal(map[string]string{"hubId": hub})
			window.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent("myco-superagent-setup",{detail:%s}))`, detail))
			return
		}
		detail, _ := json.Marshal(map[string]string{"hubId": hub, "agent": agent})
		qlog.Printf("main window: show, then open %s in %s", agent, hub)
		window.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent("myco-open-member",{detail:%s}))`, detail))
	})
	// myco://add-hub?link=… (an app link's "open in the app" button): the
	// UI picks it up and offers to add the hub.
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
		u := e.Context().URL()
		// myco://app?hub=&page=&name= (an installed app's launcher): that
		// page in its own window, not the App's. (From a goroutine: the
		// window is made on the main thread, where this may run.)
		if strings.HasPrefix(u, "myco://app?") {
			if l, err := url.Parse(u); err == nil {
				q := l.Query()
				go func() { _ = openPageWindow(q.Get("hub"), q.Get("page"), q.Get("name")) }()
			}
			return
		}
		if strings.HasPrefix(u, "myco://") {
			onLink(u)
			show()
		}
	})

	// The menu bar, in the App's language (the system's until the pages
	// have said); redrawn when it changes, with the tray menu.
	menuSend := func(cmd string) {
		show()
		window.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent("myco-menu",{detail:%q}))`, cmd))
	}
	menuZh := trayText(systemPrefersChinese())
	if l := readUILang(h); l != "" {
		menuZh = trayLanguage(l)
	}
	screenPickerChinese.Store(menuZh == "zh" || menuZh == "zh-Hant")
	if screenPickerInstall != nil {
		screenPickerInstall()
	}
	app.Menu.Set(appMenu(app, menuZh, menuSend))

	// Clicking the menu-bar icon opens its menu (the Mac way): the agents'
	// status at a glance, then open / restart the runner / quit.
	menu := newTrayMenu(app, h, show, menuSend, app.Quit)
	trayLang := uiLangHook
	uiLangHook = func(l string) {
		screenPickerChinese.Store(l == "zh" || l == "zh-Hant")
		trayLang(l)
		// The menu bar is the main thread's.
		application.InvokeAsync(func() { app.Menu.Set(appMenu(app, trayLanguage(l), menuSend)) })
	}
	tray := app.SystemTray.New()
	tray.SetTemplateIcon(trayIcon)
	tray.SetTooltip("myco")
	tray.SetMenu(menu.menu)
	menu.keepFresh(30 * time.Second)

	setRelaunch(func() {
		if bundle := appBundle(); bundle != "" {
			// A detached shell reopens the (new) bundle once this one is gone.
			cmd := exec.Command("/bin/sh", "-c", "sleep 1; exec /usr/bin/open -n \"$0\"", bundle)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			_ = cmd.Start()
		}
		app.Quit()
	})

	return app.Run()
}

// quitRunning is for Linux, where the app has no tray menu to quit from.
func quitRunning() error { return errors.New("quit the app from its menu") }
