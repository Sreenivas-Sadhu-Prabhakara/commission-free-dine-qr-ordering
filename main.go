// Command commission-free-dine-qr-ordering lets a cafe, a quick-service counter
// or a food-court stall take orders from a QR card on the table, send them to
// a kitchen screen, and collect payment by UPI (India) or QR Ph (Philippines)
// straight into the shop's own account — no aggregator, no per-order
// commission.
//
// It is one binary with no dependencies outside the Go standard library. It
// runs on a laptop or mini-PC in the shop, keeps everything in a plain JSON
// file beside it, and makes no outbound network connection of any kind:
// customers' phones talk to it over the shop's own Wi-Fi.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/commission-free-dine-qr-ordering/internal/shop"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; use 0.0.0.0:8080 so phones on the shop Wi-Fi can reach it")
	data := flag.String("data", "./commission-free-dine-qr-ordering-data.json", "path to the local data file")
	flag.Parse()

	if err := run(*addr, *data); err != nil {
		log.Fatalf("commission-free-dine-qr-ordering: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	lan := lanURLs(listener.Addr().(*net.TCPAddr), port)

	server := &http.Server{
		Handler:           NewServer(store, ui, lan),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	var key string
	store.Read(func(sh *shop.Shop) { key = sh.StaffKey })
	out := log.New(os.Stdout, "", 0)
	out.Printf("Commission-free dine-in QR ordering")
	out.Printf("  staff screens  http://localhost:%d/", port)
	out.Printf("  staff key      %s   (type this into the staff screen once per device)", key)
	out.Printf("  data file      %s", store.Path())
	if len(lan) == 0 {
		out.Printf("  customers      not reachable: listening on loopback only — restart with -addr 0.0.0.0:%d", port)
	}
	for _, u := range lan {
		out.Printf("  customers      %s   (set this as the public address before printing table cards)", u)
	}
	out.Printf("  offline        nothing is sent to the internet; stop with Ctrl-C")

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// lanURLs lists the private IPv4 addresses phones on the same network could
// use, when the listener is not bound to loopback.
func lanURLs(bound *net.TCPAddr, port int) []string {
	if bound.IP.IsLoopback() {
		return nil
	}
	if !bound.IP.IsUnspecified() {
		return []string{fmt.Sprintf("http://%s", net.JoinHostPort(bound.IP.String(), fmt.Sprint(port)))}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.To4() == nil || !ipnet.IP.IsPrivate() {
			continue
		}
		out = append(out, fmt.Sprintf("http://%s:%d", ipnet.IP.String(), port))
	}
	return out
}
