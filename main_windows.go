package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"jiezhezoo/internal/scheduler"
)

//go:embed frontend
var files embed.FS

const appName = "接着做"

const (
	widgetWidth          = 345
	widgetCompactHeight  = 124
	widgetExpandedHeight = 422
)

type Desktop struct {
	store            *scheduler.Store
	path             string
	cancel           context.CancelFunc
	poll             sync.WaitGroup
	toasts           *notifications.NotificationService
	api              *localAPI
	window           *application.WebviewWindow
	widget           *application.WebviewWindow
	ready            atomic.Bool
	widgetPositioned bool
}

func (d *Desktop) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	store, err := scheduler.Open(d.path, os.Getenv("JIEZHEZUO_AGENT_ENABLED") == "1")
	if err != nil {
		return err
	}
	if err := store.Recover(); err != nil {
		store.Close()
		return err
	}
	d.store = store
	if err := d.toasts.ServiceStartup(ctx, options); err != nil {
		log.Printf("Windows notifications: %v", err)
		d.toasts = nil
	}
	ctx, d.cancel = context.WithCancel(ctx)
	if api, err := startLocalAPI(ctx, filepath.Dir(d.path), store, d.widgetState); err != nil {
		log.Printf("Local API: %v", err)
	} else {
		d.api = api
	}
	d.poll.Go(func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			notices, err := store.Poll()
			if err != nil {
				log.Print(err)
			}
			for index, item := range notices {
				if d.toasts != nil {
					err := d.toasts.SendNotification(notifications.NotificationOptions{
						ID:    fmt.Sprintf("%d-%d", time.Now().UnixNano(), index),
						Title: item.Title, Body: item.Body,
						Data: map[string]any{"view": item.View},
					})
					if err != nil {
						log.Print(err)
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	return nil
}

func (d *Desktop) ServiceShutdown() error {
	if d.store == nil {
		return nil
	}
	d.cancel()
	if err := d.api.close(); err != nil {
		log.Printf("Local API shutdown: %v", err)
	}
	d.poll.Wait()
	if d.toasts != nil {
		if err := d.toasts.ServiceShutdown(); err != nil {
			log.Print(err)
		}
	}
	return errors.Join(d.store.Recover(), d.store.Close())
}

func (d *Desktop) Home() (scheduler.Snapshot, error) { return d.store.Home() }

func (d *Desktop) Execute(command scheduler.Command) error { return d.store.Execute(command) }

func (d *Desktop) ShowWidget() {
	application.InvokeSync(d.showWidget)
}

func (d *Desktop) HideWidget() {
	application.InvokeSync(d.hideWidget)
}

func (d *Desktop) SetWidgetExpanded(expanded bool) {
	application.InvokeSync(func() {
		if d.widget.IsVisible() {
			d.resizeWidget(expanded)
		}
	})
}

func (d *Desktop) resizeWidget(expanded bool) {
	height := widgetCompactHeight
	if expanded {
		height = widgetExpandedHeight
	}
	d.widget.SetSize(widgetWidth, height)
}

func (d *Desktop) hideWidget() {
	d.widget.Hide()
	d.resizeWidget(false)
	d.widget.EmitEvent("widget:hidden")
}

func (d *Desktop) showWidget() {
	d.widget.Show()
	if !d.widgetPositioned {
		if screen, err := d.widget.GetScreen(); err == nil && screen != nil {
			width, _ := d.widget.Size()
			d.widget.SetRelativePosition(max(0, screen.WorkArea.Width-width-24), 24)
			d.widgetPositioned = true
		}
	}
}

func (d *Desktop) widgetState(ctx context.Context, change widgetChange) (widgetState, error) {
	if !d.ready.Load() || ctx.Err() != nil {
		return widgetState{}, errors.New("desktop unavailable")
	}
	if change.Opacity != nil {
		err := d.store.Execute(scheduler.Command{Action: "widget_opacity",
			Settings: scheduler.Settings{WidgetOpacity: *change.Opacity}})
		if err != nil {
			return widgetState{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	result := make(chan widgetState, 1)
	application.InvokeAsync(func() {
		if ctx.Err() != nil {
			return
		}
		if change.Visible != nil {
			if *change.Visible {
				d.showWidget()
			} else {
				d.hideWidget()
			}
		}
		hwnd := w32.HWND(uintptr(d.widget.NativeWindow()))
		topmost := w32.GetWindowLong(hwnd, w32.GWL_EXSTYLE)&w32.WS_EX_TOPMOST != 0
		result <- widgetState{Visible: d.widget.IsVisible(), AlwaysOnTop: topmost}
	})
	select {
	case state := <-result:
		home, err := d.store.Home()
		if err != nil {
			return widgetState{}, err
		}
		state.Opacity = home.Settings.WidgetOpacity
		return state, nil
	case <-ctx.Done():
		return widgetState{}, ctx.Err()
	}
}

func (d *Desktop) OpenWaiting() {
	d.showMain()
	d.window.EmitEvent("navigate:waiting")
}

func (d *Desktop) OpenQueue() {
	d.showMain()
	d.window.EmitEvent("navigate:queue")
}

func (d *Desktop) OpenAgent(taskID, agentID int64) error {
	home, err := d.store.Home()
	if err != nil {
		return err
	}
	if !home.AgentEnabled {
		return errors.New("AI 关联功能未启用")
	}
	for _, task := range home.Tasks {
		if task.ID != taskID {
			continue
		}
		for _, agent := range task.Agents {
			if agent.ID == agentID && agent.URL != "" {
				return w32.ShellExecute(0, "open", agent.URL, "", "", w32.SW_SHOWNORMAL)
			}
		}
	}
	return errors.New("没有可打开的 Agent 会话地址")
}

func (d *Desktop) showMain() {
	application.InvokeSync(func() {
		d.window.Show()
		if d.window.IsMinimised() {
			d.window.Restore()
		}
		d.window.Focus()
	})
}

func main() {
	if err := run(); err != nil {
		log.Print(err)
		w32.MessageBox(0, "启动失败\n"+err.Error(), appName, 0x10)
	}
}

func run() error {
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "JieZheZuo")
	instanceID := "JieZheZuo.Desktop"
	notificationName := appName
	if override := os.Getenv("JIEZHEZUO_DATA_DIR"); override != "" {
		dir, err = filepath.Abs(override)
		if err != nil {
			return err
		}
		if !strings.EqualFold(dir, filepath.Join(base, "JieZheZuo")) {
			profileID := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(dir))))[:16]
			instanceID += "." + profileID
			notificationName += " (" + profileID + ")"
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if file, err := os.OpenFile(filepath.Join(dir, "app.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600); err == nil {
		defer file.Close()
		log.SetOutput(file)
	}
	assets, err := fs.Sub(files, "frontend")
	if err != nil {
		return err
	}
	toasts := notifications.New()
	desktop := &Desktop{path: filepath.Join(dir, "tasks.db"), toasts: toasts}
	toasts.OnNotificationResponse(func(result notifications.NotificationResult) {
		switch result.Response.UserInfo["view"] {
		case "waiting":
			desktop.OpenWaiting()
		case "queue":
			desktop.OpenQueue()
		default:
			desktop.showMain()
		}
	})
	icon := appIcon()
	app := application.New(application.Options{
		Name: notificationName, Description: "任务跟进与专注", Icon: icon,
		Assets:   application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Services: []application.Service{application.NewService(desktop)},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           filepath.Join(dir, "webview"),
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if desktop.ready.Load() {
					desktop.showMain()
				}
			},
		},
	})
	desktop.window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: appName, Width: 1180, Height: 820, MinWidth: 700, MinHeight: 590, URL: "/",
		BackgroundColour: application.NewRGB(247, 246, 241),
	})
	desktop.window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		desktop.window.Hide()
	})
	desktop.widget = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "widget", Title: "接着做 · 桌面小窗",
		Width: widgetWidth, Height: widgetCompactHeight, URL: "/widget.html",
		Hidden: true, AlwaysOnTop: true, Frameless: true, DisableResize: true,
		Windows:        application.WindowsWindow{HiddenOnTaskbar: true, DisableFramelessWindowDecorations: true},
		BackgroundType: application.BackgroundTypeTransparent,
	})
	desktop.widget.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		desktop.hideWidget()
	})
	menu := app.Menu.New()
	menu.Add("打开接着做").OnClick(func(*application.Context) { desktop.showMain() })
	menu.Add("打开桌面小窗").OnClick(func(*application.Context) { desktop.ShowWidget() })
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) { app.Quit() })
	tray := app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip(appName)
	tray.SetMenu(menu).OnClick(desktop.showMain)
	app.Event.OnApplicationEvent(events.Windows.ApplicationStarted, func(*application.ApplicationEvent) {
		desktop.ready.Store(true)
	})
	app.Event.OnApplicationEvent(events.Common.SystemWillSleep, func(*application.ApplicationEvent) {
		desktop.store.SetSuspended(true)
	})
	app.Event.OnApplicationEvent(events.Common.SystemDidWake, func(*application.ApplicationEvent) {
		desktop.store.SetSuspended(false)
	})
	return app.Run()
}

func appIcon() []byte {
	const size = 64
	icon := image.NewNRGBA(image.Rect(0, 0, size, size))
	background := color.NRGBA{R: 171, G: 209, B: 137, A: 255}
	arrow := color.NRGBA{R: 33, G: 59, B: 47, A: 255}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := x - min(max(x, 14), 49)
			dy := y - min(max(y, 14), 49)
			if dx*dx+dy*dy < 14*14 {
				icon.SetNRGBA(x, y, background)
			}
			if (x >= 14 && x <= 46 && y >= 29 && y <= 34) ||
				(x >= 31 && x <= 49 && (abs(x-49+abs(y-32)) <= 3) && abs(y-32) <= 16) {
				icon.SetNRGBA(x, y, arrow)
			}
		}
	}
	var output bytes.Buffer
	_ = png.Encode(&output, icon)
	return output.Bytes()
}

func abs(value int) int { return max(value, -value) }
