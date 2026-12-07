// Command vision-server is a disposable R43-5 fixture: it runs one VLESS
// Vision inbound with the pinned Xray core so the product's
// xtls-rprx-vision-udp443 path can be exercised against UDP/443 locally.
// Test-only; never part of the product, and it only ever listens on a loopback
// address supplied by the caller.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"

	_ "github.com/xtls/xray-core/main/distro/all"
)

func main() {
	listen := flag.String("listen", "127.0.0.1", "loopback listen address")
	port := flag.Int("port", 443, "TCP listen port")
	uuid := flag.String("uuid", "", "VLESS client UUID")
	cert := flag.String("cert", "", "PEM certificate")
	key := flag.String("key", "", "PEM private key")
	sni := flag.String("sni", "localhost", "TLS server name")
	flag.Parse()
	if *uuid == "" || *cert == "" || *key == "" {
		fmt.Fprintln(os.Stderr, "vision-server: -uuid, -cert and -key are required")
		os.Exit(2)
	}
	cfg := map[string]any{
		"log": map[string]any{"loglevel": "warning", "access": "none"},
		"inbounds": []any{map[string]any{
			"tag": "in", "listen": *listen, "port": *port, "protocol": "vless",
			"settings": map[string]any{
				"clients":    []any{map[string]any{"id": *uuid, "flow": "xtls-rprx-vision"}},
				"decryption": "none",
			},
			"streamSettings": map[string]any{
				"network":  "tcp",
				"security": "tls",
				"tlsSettings": map[string]any{
					"serverName": *sni,
					"certificates": []any{map[string]any{
						"certificateFile": *cert, "keyFile": *key,
					}},
				},
			},
		}},
		"outbounds": []any{map[string]any{
			"tag": "direct", "protocol": "freedom",
			"settings": map[string]any{"finalRules": []any{
				map[string]any{"action": "allow", "network": "tcp", "ip": []string{"127.0.0.0/8", "203.0.113.0/24"}},
				map[string]any{"action": "allow", "network": "udp", "ip": []string{"127.0.0.0/8", "203.0.113.0/24"}},
			}},
		}},
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vision-server: config: %v\n", err)
		os.Exit(2)
	}
	conf, err := serial.LoadJSONConfig(bytes.NewReader(raw))
	if err != nil {
		fmt.Fprintf(os.Stderr, "vision-server: config: %v\n", err)
		os.Exit(2)
	}
	inst, err := core.New(conf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vision-server: new: %v\n", err)
		os.Exit(2)
	}
	if err := inst.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "vision-server: start: %v\n", err)
		os.Exit(2)
	}
	fmt.Println("READY")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	_ = inst.Close()
}
