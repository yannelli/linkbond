package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
)

const version = "1.15.0"

func serve(ctx context.Context) error {
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if dir == "" {
		dir = configDir
	}
	config, err := identity(dir, "peer.pem", true)
	if err != nil {
		return err
	}
	tun, err := openTunnel(true)
	if err != nil {
		return err
	}
	defer tun.Close()
	b := newBond(tun, true)
	var size atomic.Int64
	b.resize = func(n int) {
		if size.Swap(int64(n)) != int64(n) {
			if _, err := command("ip", "link", "set", "dev", tunnel, "mtu", fmt.Sprint(n)); err != nil {
				log.Print(err)
			}
		}
	}
	// linkbond/5: datagrams arrive on the TLS port. Without a UDP socket, offer linkbond/4 only.
	if udp, err := listenDatagrams(ctx, ":"+port); err != nil {
		log.Print(err)
		config.NextProtos = slices.DeleteFunc(config.NextProtos, func(p string) bool { return p == datagramProtocol })
	} else {
		b.datagrams = udp
		defer udp.conn.Close()
		go udp.run()
	}
	lc := net.ListenConfig{}
	lc.SetMultipathTCP(true)
	listener, err := lc.Listen(ctx, "tcp4", ":"+port)
	if err != nil {
		return err
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	go func() {
		if err := b.sendPackets(); err != nil && !errors.Is(err, os.ErrClosed) {
			log.Print(err)
			listener.Close()
		}
	}()
	slots := make(chan struct{}, 32)
	for {
		raw, err := listener.Accept()
		if err != nil {
			return err
		}
		if sc, err := raw.(*net.TCPConn).SyscallConn(); err == nil {
			sc.Control(tunePath)
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				b.runLane(ctx, tls.Server(raw, config), 0, &health{}, nil)
			}()
		default:
			raw.Close()
		}
	}
}

func run(ctx context.Context) error {
	if len(os.Args) >= 2 && os.Args[1] == "setup" {
		return runSetup(ctx, os.Args[2:])
	}
	if len(os.Args) == 4 && os.Args[1] == "router-speed" {
		return routerSpeed(ctx, os.Args[2], os.Args[3])
	}
	if len(os.Args) != 2 {
		return errors.New("use linkbond setup [server|client], status, version, keygen, server, client or router")
	}
	switch os.Args[1] {
	case "keygen":
		return generate(configDir)
	case "server":
		return serve(ctx)
	case "version", "--version":
		fmt.Println("LinkBond " + version)
		return nil
	case "status":
		return showStatus()
	case "router-pair":
		return routerPair(ctx)
	case "router-vpn-cleanup":
		return (routerVPN{}).sync(false)
	case "client-cleanup":
		address, err := os.ReadFile(configDir + "/server")
		if err != nil {
			return err
		}
		return cleanupHost(strings.TrimSpace(string(address)))
	case "router", "client":
		servers, err := loadServers(configDir)
		if err != nil {
			return err
		}
		return manage(ctx, servers, os.Args[1] == "client")
	default:
		return errors.New("unknown role")
	}
}

func main() {
	ctx := context.Background()
	if len(os.Args) > 1 && os.Args[1] != "setup" {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
		defer stop()
	}
	if err := run(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "LinkBond:", err)
		os.Exit(1)
	}
}
