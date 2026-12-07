package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"jiezhezoo/internal/scheduler"
)

type widgetState struct {
	Visible     bool `json:"visible"`
	AlwaysOnTop bool `json:"alwaysOnTop"`
	Opacity     int  `json:"opacity"`
}

type widgetChange struct {
	Visible *bool `json:"visible"`
	Opacity *int  `json:"opacity"`
}

type localAPI struct {
	server *http.Server
	info   string
}

func startLocalAPI(ctx context.Context, dir string, store *scheduler.Store, widget func(context.Context, widgetChange) (widgetState, error)) (*localAPI, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	api := &localAPI{info: filepath.Join(dir, "api.json")}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		listener.Close()
		return nil, err
	}
	token := hex.EncodeToString(secret[:])
	baseURL := "http://" + listener.Addr().String() + "/v1"
	info, err := json.MarshalIndent(struct {
		BaseURL string `json:"baseUrl"`
		Token   string `json:"token"`
		PID     int    `json:"pid"`
	}{baseURL, token, os.Getpid()}, "", "  ")
	if err != nil {
		listener.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/home", func(w http.ResponseWriter, r *http.Request) {
		home, err := store.Home()
		if err != nil {
			log.Printf("API home: %v", err)
			writeAPIError(w, http.StatusInternalServerError, "读取任务失败")
			return
		}
		writeAPI(w, http.StatusOK, home)
	})
	mux.HandleFunc("POST /v1/agent-events", func(w http.ResponseWriter, r *http.Request) {
		var signal scheduler.AgentSignal
		if !readAPI(w, r, &signal) {
			return
		}
		if err := store.SignalAgent(signal); err != nil {
			log.Printf("API agent event: %v", err)
			writeAPIError(w, http.StatusInternalServerError, "保存 Agent 状态失败")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/commands", func(w http.ResponseWriter, r *http.Request) {
		var command scheduler.Command
		if !readAPI(w, r, &command) {
			return
		}
		result, err := store.ExecuteWithResult(command)
		if err != nil {
			var validation scheduler.ValidationError
			if errors.As(err, &validation) {
				writeAPIError(w, http.StatusUnprocessableEntity, validation.Error())
			} else {
				log.Printf("API command: %v", err)
				writeAPIError(w, http.StatusInternalServerError, "保存操作失败")
			}
			return
		}
		writeAPI(w, http.StatusOK, result)
	})
	handleWidget := func(w http.ResponseWriter, r *http.Request) {
		var change widgetChange
		if r.Method == http.MethodPut {
			if !readAPI(w, r, &change) {
				return
			}
			if change.Visible == nil && change.Opacity == nil {
				writeAPIError(w, http.StatusBadRequest, "请提供 visible 或 opacity")
				return
			}
		}
		state, err := widget(r.Context(), change)
		if err != nil {
			var validation scheduler.ValidationError
			if errors.As(err, &validation) {
				writeAPIError(w, http.StatusUnprocessableEntity, validation.Error())
			} else {
				log.Printf("API widget: %v", err)
				writeAPIError(w, http.StatusServiceUnavailable, "桌面小窗暂不可用")
			}
			return
		}
		writeAPI(w, http.StatusOK, state)
	}
	mux.HandleFunc("GET /v1/widget", handleWidget)
	mux.HandleFunc("PUT /v1/widget", handleWidget)
	api.server = &http.Server{
		ReadTimeout:    5 * time.Second,
		WriteTimeout:   5 * time.Second,
		IdleTimeout:    15 * time.Second,
		MaxHeaderBytes: 8 << 10,
		BaseContext:    func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if r.Host != listener.Addr().String() || r.Header.Get("Origin") != "" {
				writeAPIError(w, http.StatusForbidden, "只接受本机客户端请求")
				return
			}
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
				writeAPIError(w, http.StatusUnauthorized, "需要有效的 API 令牌")
				return
			}
			mux.ServeHTTP(w, r)
		}),
	}
	temp, err := os.CreateTemp(dir, "api-*.tmp")
	if err != nil {
		listener.Close()
		return nil, err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(info)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		listener.Close()
		return nil, err
	}
	if err := os.Rename(temp.Name(), api.info); err != nil {
		listener.Close()
		return nil, err
	}
	go func() {
		if err := api.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Local API: %v", err)
		}
	}()
	return api, nil
}

func (api *localAPI) close() error {
	if api == nil {
		return nil
	}
	return errors.Join(api.server.Close(), os.Remove(api.info))
}

func readAPI(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("JSON 无效 (%v)", err))
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeAPIError(w, http.StatusBadRequest, "请发送一个 JSON 值")
		return false
	}
	return true
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeAPI(w, status, map[string]string{"error": message})
}

func writeAPI(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
