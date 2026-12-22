package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	installedBinary = "/usr/local/bin/linkbond"
	unitPath        = "/etc/systemd/system/linkbond.service"
	networkPath     = "/usr/local/libexec/linkbond-server-network"
	rolePath        = configDir + "/role"
)

//go:embed linkbond.service
var serverUnit string

//go:embed linkbond-client.service
var clientUnit string

//go:embed server-network.sh
var serverNetwork []byte

type wizard struct {
	in    *bufio.Scanner
	out   io.Writer
	color bool
}

func (w wizard) title(step, name string) {
	if w.color {
		fmt.Fprintf(w.out, "\n\033[1;36m  %s\033[0m   \033[1m%s\033[0m\n", step, name)
	} else {
		fmt.Fprintf(w.out, "\n  %s   %s\n", step, name)
	}
}

func (w wizard) line(text string, args ...any) {
	fmt.Fprintf(w.out, "  "+text+"\n", args...)
}

func (w wizard) ask(question, fallback string) (string, error) {
	if fallback != "" {
		question += " [" + fallback + "]"
	}
	fmt.Fprintf(w.out, "\n  %s > ", question)
	if !w.in.Scan() {
		return "", errors.New("Setup closed. Run it again to continue.")
	}
	s := strings.TrimSpace(w.in.Text())
	if s == "" {
		s = fallback
	}
	if strings.EqualFold(s, "q") {
		return "", context.Canceled
	}
	return s, nil
}

func (w wizard) choice(question, fallback string, options ...string) (string, error) {
	if w.color && len(options) <= 9 {
		if pick, err := w.menu(question, fallback, options); err != nil || pick != "" {
			return pick, err
		}
	}
	for i, option := range options {
		w.line("%d   %s", i+1, option)
	}
	for {
		answer, err := w.ask(question, fallback)
		if err != nil {
			return "", err
		}
		for i := range options {
			if answer == fmt.Sprint(i+1) {
				return answer, nil
			}
		}
		w.line("Choose a number from 1 to %d, or q to quit.", len(options))
	}
}

func (w wizard) confirm(question string) error {
	answer, err := w.ask(question, "y/N")
	if err != nil {
		return err
	}
	if strings.EqualFold(answer, "yes") || strings.EqualFold(answer, "y") {
		return nil
	}
	return context.Canceled
}

func (w wizard) mode() (string, error) {
	option, err := w.choice("Connection mode", "1",
		"Balanced    Use speed or extra copies as conditions change.",
		"Bonded      Share traffic across connections for speed.",
		"Redundant   Send copies on every eligible link. Uses more data.")
	return map[string]string{"1": "balanced", "2": "bonded", "3": "redundant"}[option], err
}

func priorityLabel(priority, effective string) string {
	if priority == "auto" {
		return "automatic (" + effective + ")"
	}
	if priority == "" {
		return "primary"
	}
	return priority
}

func (w wizard) setPriority(file string, links []uplink) error {
	priorities, err := readPriorities(file)
	if err != nil {
		return err
	}
	available := make(map[string]bool)
	for name := range priorities {
		available[name] = false
	}
	for _, link := range links {
		available[link.Name] = true
	}
	if len(available) == 0 {
		return errors.New("Connect at least one IPv4 network first, then run setup again.")
	}
	names := slices.Sorted(maps.Keys(available))
	var options []string
	for _, name := range names {
		priority := priorityFor(priorities, name)
		label := priorityLabel(priority, effectivePriority(name, priority))
		if !available[name] {
			label += "  ·  not detected"
		}
		options = append(options, fmt.Sprintf("%-15s  %s", name, label))
	}
	w.title("Manage", "Link priorities")
	w.line("Primary is the default. Standby links send small heartbeats.")
	w.line("If the tunnel is down, normal routing can use any link.")
	pick, err := w.choice("Choose a link", "1", options...)
	if err != nil {
		return err
	}
	i, _ := strconv.Atoi(pick)
	name := names[i-1]
	current := priorityFor(priorities, name)
	values := []string{"primary", "auto", "secondary", "backup", "never"}
	initial := strconv.Itoa(slices.Index(values, current) + 1)
	w.line("Secondary and Backup need LinkBond 1.5 or later on the server.")
	pick, err = w.choice("Priority: "+name, initial,
		"Primary     Use whenever available.",
		"Automatic   Use "+effectivePriority(name, "auto")+" for this link.",
		"Secondary   Help when primary links are busy or unavailable.",
		"Backup      Use only if all primary and secondary links fail.",
		"Never       Exclude from LinkBond, including heartbeats.")
	if err != nil {
		return err
	}
	i, _ = strconv.Atoi(pick)
	priority := values[i-1]
	if priority == current {
		return nil
	}
	if priority == "primary" {
		delete(priorities, name)
	} else {
		priorities[name] = priority
	}
	if err = validatePriorities(priorities); err != nil {
		return err
	}
	data, err := json.Marshal(priorities)
	if err != nil {
		return err
	}
	if err = writeAtomic(file, data, 0600); err != nil {
		return err
	}
	w.line("Saved %s for %s.", priorityLabel(priority, effectivePriority(name, priority)), name)
	return nil
}

func (w wizard) setTransport(file string) error {
	transports, err := readTransports(file)
	if err != nil {
		return err
	}
	var options []string
	for _, mode := range transportModes {
		options = append(options, fmt.Sprintf("%-11s  %s", mode, cmp.Or(transports[mode], "auto")))
	}
	w.title("Manage", "Transport by mode")
	w.line("Changing the active mode's transport reconnects affected links.")
	pick, err := w.choice("Choose a mode", "1", options...)
	if err != nil {
		return err
	}
	i, _ := strconv.Atoi(pick)
	mode := transportModes[i-1]
	current := cmp.Or(transports[mode], "auto")
	initial := strconv.Itoa(slices.Index(transportChoices, current) + 1)
	w.line("If UDP is unavailable, LinkBond uses TCP.")
	w.line("On a 1.15 server, both UDP options use Auto.")
	pick, err = w.choice("Transport: "+mode, initial,
		"Auto                  Use UDP when available.",
		"TCP only              Use TCP in both directions.",
		"UDP for speed         Allow longer queues on mobile links.",
		"UDP for low latency   Keep queues short to reduce delay.")
	if err != nil {
		return err
	}
	i, _ = strconv.Atoi(pick)
	value := transportChoices[i-1]
	if value == current {
		return nil
	}
	if value == "auto" {
		delete(transports, mode)
	} else {
		transports[mode] = value
	}
	data, err := json.Marshal(transports)
	if err != nil {
		return err
	}
	if err = writeAtomic(file, data, 0600); err != nil {
		return err
	}
	w.line("Saved %s for %s mode.", value, mode)
	return nil
}

func publicIP(ctx context.Context, tunnelOnly bool) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://ip.openmptcprouter.com", nil)
	if err != nil {
		return ""
	}
	var dialer net.Dialer
	if tunnelOnly {
		dialer.LocalAddr = &net.TCPAddr{IP: net.ParseIP(clientIP)}
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", address)
	}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport}
	res, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64))
	ip, errIP := netip.ParseAddr(strings.TrimSpace(string(data)))
	if err != nil || res.StatusCode != 200 || errIP != nil || !validEndpoint(ip) {
		return ""
	}
	return ip.String()
}

func (w wizard) endpoint(ctx context.Context) (netip.Addr, error) {
	w.line("Use the address your client can reach. For a home server, forward")
	w.line("TCP port %s to this computer. On a VPS, allow it in the firewall.", port)
	w.line("Looking up the public IPv4 address at ip.openmptcprouter.com...")
	suggestion := publicIP(ctx, false)
	for {
		answer, err := w.ask("Server IPv4 address", suggestion)
		if err != nil {
			return netip.Addr{}, err
		}
		if addr, err := netip.ParseAddr(answer); err == nil && validEndpoint(addr) {
			return addr, nil
		}
		w.line("Enter an IPv4 address, for example 203.0.113.20.")
	}
}

func (w wizard) offer(ctx context.Context, ip netip.Addr, original []byte) error {
	cert, err := localIdentity(configDir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", ":"+port)
	if err != nil {
		return fmt.Errorf("cannot listen on TCP %s: %w", port, err)
	}
	invite := newInvitation(ip, cert)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	w.title("3 / 3", "Connect one router or Linux computer")
	w.line("Keep this window open. Copy the entire line below within 10 minutes.")
	w.line("")
	w.line("%s", invite.code())
	w.line("")
	w.line("Router   Open Applications > LinkBond and paste the code.")
	w.line("Linux    Run sudo sh setup.sh client on your other computer.")
	w.line("Waiting for your device on %s:%s...", ip, port)
	err = acceptPair(ctx, ln, cert, invite, func(data []byte) error {
		if original != nil {
			if !bytes.Equal(original, data) {
				return errors.New("This code only works on the original device. Its certificate did not match.")
			}
			return nil
		}
		return writeAtomic(configDir+"/peer.pem", data, 0644)
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("The code expired. Run sudo linkbond setup for a new one.")
	}
	return err
}

func (w wizard) join(ctx context.Context) error {
	w.title("3 / 3", "Pair this computer")
	w.line("Keep the server setup window open. Your code starts with LB1-.")
	for {
		code, err := w.ask("Paste the code", "")
		if err != nil {
			return err
		}
		if _, err = pairClient(ctx, configDir, code, "My server"); err == nil {
			return nil
		}
		var pathErr *os.PathError
		if errors.As(err, &pathErr) || exists(configDir+"/peer.pem") {
			return err
		}
		w.line("%s", err)
	}
}

func systemctl(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (w wizard) preflight(role string) error {
	if !exists("/run/systemd/system") {
		return errors.New("Use a Linux host running systemd. For a GL.iNet router, choose the router installer.")
	}
	if f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0); err != nil {
		return errors.New("Enable TUN on this machine. In a container, pass through /dev/net/tun first.")
	} else {
		f.Close()
	}
	if exists("/sys/class/net/" + tunnel) {
		return errors.New("tunbond is already in use. Stop the existing tunnel before setup.")
	}
	var missing []string
	if _, err := exec.LookPath("ip"); err != nil {
		missing = append(missing, "iproute2")
	}
	if _, err := exec.LookPath("nft"); role == "server" && err != nil {
		missing = append(missing, "nftables")
	}
	if len(missing) != 0 {
		names := strings.Join(missing, " ")
		if _, err := exec.LookPath("apt-get"); err != nil {
			return fmt.Errorf("install %s from your Linux package manager first", names)
		}
		if err := w.confirm("Install required networking tools with apt: " + names + "?"); err != nil {
			return err
		}
		args := append([]string{"install", "-y", "--no-remove", "--no-upgrade", "--no-install-recommends"}, missing...)
		cmd := exec.Command("apt-get", args...)
		cmd.Stdout, cmd.Stderr = w.out, w.out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("run sudo apt update && sudo apt install %s and start setup again", names)
		}
	}
	if role == "server" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/sh", "-s", "--", "check")
		cmd.Stdin = strings.NewReader(string(serverNetwork))
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("network check failed: %w: %s", err, out)
		}
	}
	return nil
}

func install(role string) error {
	unit := clientUnit
	if role == "server" {
		unit = strings.Replace(serverUnit, "[Service]", "[Service]\nExecStartPre=+"+networkPath+" up\nExecStopPost=+"+networkPath+" down", 1)
		if err := os.MkdirAll(filepath.Dir(networkPath), 0755); err != nil {
			return err
		}
		if err := writeAtomic(networkPath, serverNetwork, 0755); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(installedBinary), 0755); err != nil {
		return err
	}
	binary, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return err
	}
	if err = writeAtomic(installedBinary, binary, 0755); err != nil {
		return err
	}
	if err = writeAtomic(unitPath, []byte(unit), 0644); err != nil {
		return err
	}
	return systemctl("daemon-reload")
}

func (w wizard) start(role string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := systemctl("restart", "linkbond"); err != nil {
		return err
	}
	err := w.verify(ctx, role)
	if err == nil {
		err = systemctl("enable", "linkbond")
	}
	if err != nil {
		if cleanup := systemctl("disable", "--now", "linkbond"); cleanup != nil {
			return errors.Join(err, cleanup)
		}
		w.line("LinkBond stopped. Your pairing is saved. Run sudo linkbond setup to retry.")
	}
	return err
}

func (w wizard) verify(ctx context.Context, role string) error {
	w.title("LinkBond", "Checking your connection")
	for range 40 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
		if role == "server" {
			if exists("/sys/class/net/"+tunnel) && systemctl("is-active", "--quiet", "linkbond") == nil {
				w.line("Server ready. Turn on LinkBond on your paired device.")
				return nil
			}
		} else if s, err := currentStatus(hostStatus); err == nil {
			switch s.State {
			case "bonded", "redundant", "single":
				if err := showStatus(); err != nil {
					return err
				}
				w.line("Checking internet access through the server...")
				if address := publicIP(ctx, true); address != "" {
					w.line("Connected. Your public IPv4 address is %s.", address)
					return nil
				}
				return errors.New("The internet check failed. Check the server firewall and internet access.")
			case "error":
				return errors.New(s.Message)
			}
		}
	}
	return errors.New("Connection not confirmed. Check TCP port 65461 on the server.")
}

func currentStatus(path string) (report, error) {
	var s report
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	if err == nil && time.Since(time.Unix(s.Updated, 0)) > 10*time.Second {
		err = errors.New("waiting for a fresh status update")
	}
	return s, err
}

func (p pathReport) status() string {
	text := priorityLabel(p.Priority, p.EffectivePriority)
	switch {
	case p.Priority == "never":
		text += " · excluded"
	case !p.Online:
		text += " · offline"
	default:
		if p.ISP != "" {
			text += " · " + p.ISP
		}
		if p.TransportPolicy != "" {
			if p.UDP {
				text += " · UDP (" + p.TransportPolicy + ")"
			} else if p.TransportPolicy == "tcp" {
				text += " · TCP"
			} else {
				text += " · TCP fallback"
			}
		}
		if p.Standby {
			text += " · standby"
		}
		text += fmt.Sprintf(" · %.1f ms · quality %.2f/4.5", p.RTT, p.MOS)
	}
	if p.Error != "" {
		text += " · " + p.Error
	}
	return text
}

func showStatus() error {
	path := hostStatus
	if exists("/etc/config/linkbond") {
		path = statusPath
	} else {
		if err := systemctl("is-active", "--quiet", "linkbond"); err != nil {
			return errors.New("LinkBond is stopped. Run sudo linkbond setup to start it.")
		}
		if !exists(configDir + "/server") {
			fmt.Printf("  Server running on TCP %s.\n", port)
			return nil
		}
	}
	s, err := currentStatus(path)
	if err != nil {
		return err
	}
	fmt.Printf("  %s  ·  %s  ·  %s\n", s.Server, s.State, s.Message)
	for _, p := range s.Paths {
		fmt.Printf("  %-12s  %s\n", p.Name, p.status())
	}
	return nil
}

func (w wizard) manage(role string) error {
	active := systemctl("is-active", "--quiet", "linkbond") == nil
	action := "Start now and at boot"
	if active {
		action = "Disconnect and turn off automatic startup"
	}
	options := []string{"Show status", action, "Update from this copy and restart"}
	if role == "client" {
		options = append(options, "Choose a connection mode", "Set link priorities", "Set transport by mode")
	} else {
		options = append(options, "Retry an interrupted pairing with the same device")
	}
	w.title("Manage", "Linux "+role)
	pick, err := w.choice("Choose", "1", options...)
	if err != nil {
		return err
	}
	switch pick {
	case "1":
		return showStatus()
	case "2":
		if active {
			if err := systemctl("disable", "--now", "linkbond"); err != nil {
				return err
			}
			w.line("LinkBond stopped. Run sudo linkbond setup to reconnect.")
			return nil
		}
	case "3":
		if err := w.confirm("Install " + version + " and reconnect?"); err != nil {
			return err
		}
		if err := systemctl("stop", "linkbond"); err != nil {
			return err
		}
		if err := install(role); err != nil {
			return err
		}
	case "4":
		if role == "server" {
			return w.retryPair(active)
		}
		mode, err := w.mode()
		if err != nil {
			return err
		}
		if err = writeAtomic(configDir+"/mode", []byte(mode+"\n"), 0644); err != nil {
			return err
		}
		w.line("Saved %s mode.", mode)
		return nil
	case "5":
		links, err := discoverHost()
		if err != nil {
			return err
		}
		return w.setPriority(priorityFile, links)
	case "6":
		return w.setTransport(transportFile)
	}
	return w.start(role)
}

func (w wizard) retryPair(active bool) error {
	peer, err := os.ReadFile(configDir + "/peer.pem")
	if err != nil {
		return err
	}
	ip, err := w.endpoint(context.Background())
	if err != nil {
		return err
	}
	if err = w.confirm("Pause the server and issue a code only for the original device?"); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if active {
		if err = systemctl("stop", "linkbond"); err != nil {
			return err
		}
	}
	err = w.offer(ctx, ip, peer)
	if err != nil && !active {
		return err
	}
	if restart := w.start("server"); restart != nil {
		return restart
	}
	return err
}

func runSetup(ctx context.Context, args []string) error {
	if len(args) > 1 || (len(args) == 1 && args[0] != "server" && args[0] != "client") {
		return errors.New("usage: linkbond setup [server|client]")
	}
	if os.Geteuid() != 0 {
		return errors.New("Run sudo linkbond setup to install or manage the service.")
	}
	if exists("/etc/openwrt_release") {
		return errors.New("Use the router installer, then open Applications > LinkBond.")
	}
	info, err := os.Stdout.Stat()
	w := wizard{bufio.NewScanner(os.Stdin), os.Stdout, err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && os.Getenv("NO_COLOR") == ""}
	w.title("LinkBond", "Linux setup   "+version)
	w.line("Enter accepts the option in brackets. Type q to quit.")
	lock, err := lockSetup()
	if err != nil {
		return err
	}
	defer lock.Close()
	var role string
	if exists(rolePath) {
		data, err := os.ReadFile(rolePath)
		role = strings.TrimSpace(string(data))
		if err != nil || (role != "server" && role != "client") || (len(args) == 1 && args[0] != role) {
			return errors.New("This machine is already configured. Run sudo linkbond setup to manage it.")
		}
		if exists(configDir + "/peer.pem") {
			return w.manage(role)
		}
	} else if exists(unitPath) || exists(installedBinary) || exists(networkPath) || exists(configDir+"/peer.pem") || exists(configDir+"/server") {
		return errors.New("Found a manual LinkBond installation. Use the manual upgrade instructions to keep its settings.")
	} else if len(args) == 1 {
		role = args[0]
	} else {
		w.title("Setup", "What is this computer for?")
		pick, err := w.choice("Choose", "", "Server   A dedicated VPS or home server. Start here.", "Client   The Linux computer that needs the connection.")
		if err != nil {
			return err
		}
		role = map[string]string{"1": "server", "2": "client"}[pick]
	}
	w.title("1 / 3", "Check this Linux "+role)
	if err := w.preflight(role); err != nil {
		return err
	}
	var address netip.Addr
	var mode string
	if role == "server" {
		address, err = w.endpoint(ctx)
	} else {
		links, e := discoverHost()
		if e != nil || len(links) == 0 {
			return errors.New("Connect at least one IPv4 network first, then run setup again.")
		}
		for _, link := range links {
			w.line("Found %s  ·  %s", link.Device, link.Source)
		}
		mode, err = w.mode()
	}
	if err != nil {
		return err
	}
	w.title("2 / 3", "Review installation")
	if role == "server" {
		w.line("Server at %s:%s. Enable forwarding and NAT for the tunnel.", address, port)
	} else {
		w.line("Route this computer's public IPv4 traffic in %s mode.", mode)
		w.line("Local networks and IPv6 keep their usual routes.")
	}
	w.line("Install LinkBond under /usr/local and start it at boot after pairing.")
	if err = w.confirm("Continue?"); err != nil {
		return err
	}
	if err = writeAtomic(rolePath, []byte(role+"\n"), 0600); err != nil {
		return err
	}
	if err = install(role); err != nil {
		return err
	}
	if role == "server" {
		err = w.offer(ctx, address, nil)
	} else if err = writeAtomic(configDir+"/mode", []byte(mode+"\n"), 0644); err == nil {
		err = w.join(ctx)
	}
	if err != nil {
		return err
	}
	if err = w.start(role); err != nil {
		return err
	}
	w.line("Run sudo linkbond setup to manage this %s.", role)
	return nil
}
