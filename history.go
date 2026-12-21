package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"
)

// Every status sample goes straight into the hour, day and week rings, so each
// bucket holds exact sums, counts and extremes instead of averages of averages.
const (
	historyVersion = 1
	historyLinks   = 8
	historyEvents  = 512
	historyShown   = 200
	historyStep    = 2 * time.Second
	historyGap     = 10 * time.Second
	historyJump    = 5 * time.Second
	historyFresh   = 2500 * time.Millisecond
	historyPoor    = 3.6
	historyFlush   = 15 * time.Minute
	historyExpiry  = 169 * time.Hour
)

var historyMagic = [4]byte{'L', 'B', 'H', 'S'}

// Bucket widths in milliseconds, in the order of the historyStore rings.
var historyRanges = [3]struct {
	name  string
	width int64
}{{"hour", 30e3}, {"day", 600e3}, {"week", 3600e3}}

const (
	tunnelSingle uint8 = iota
	tunnelRedundant
	tunnelBonded
	tunnelWaiting
	tunnelOff
)

var tunnelStates = [...]string{"single", "redundant", "bonded", "waiting", "off"}

const (
	eventStart uint8 = iota + 1
	eventUp
	eventDown
	eventReconnect
	eventMode
	eventServer
)

var eventKinds = [...]string{"", "start", "up", "down", "reconnect", "mode", "server"}

// Durations are in deciseconds, delays in 0.1 ms and scores in hundredths.
type historyStats struct {
	Online, Degraded, Offline, Downs            uint16
	Measured, RTTMin, RTTMax, JitterMax, MOSMin uint16
	Probes, Late                                uint16
	RTTSum, JitterSum, MOSSum                   uint32
	Rx, Tx                                      uint64
}

type historyTunnel struct {
	Time           [len(tunnelStates)]uint16
	PeakRx, PeakTx uint32
	Rx, Tx         uint64
}

type historyBucket struct {
	Index  int64 // Start time divided by the range width. Zero marks an empty bucket.
	Tunnel historyTunnel
	Links  [historyLinks]historyStats
}

type historyStore struct {
	Hour [120]historyBucket
	Day  [144]historyBucket
	Week [168]historyBucket
}

type historyLink struct {
	Name [32]byte
	Seen int64 // Unix milliseconds of the last status report that listed the link
}

type historyEvent struct {
	At                int64 // Unix milliseconds
	Kind, Link, State uint8 // Link is the slot plus one, or zero for the tunnel.
}

type historyHeader struct {
	Magic   [4]byte
	Version uint16
}

type historyData struct {
	Links  [historyLinks]historyLink
	Events [historyEvents]historyEvent
	Store  historyStore
}

type historySample struct {
	state, mode    uint8 // mode is tunnelBonded, tunnelRedundant or tunnelOff
	profile        string
	session        int64
	rx, tx         uint64
	rxRate, txRate uint64
	links          []historyLinkSample
}

type historyLinkSample struct {
	name, device       string
	excluded, online   bool
	rtt, jitter        float64
	quality            *probeQuality
	rx, tx, reconnects uint64
}

type historyPath struct {
	present, online    bool
	device             string
	rx, tx, reconnects uint64
	measured           time.Time
}

type history struct {
	file, views   string
	links         [historyLinks]historyLink
	saved, live   historyStore
	events        []historyEvent
	loaded        int // Events read from the file come before this process's events.
	paths         [historyLinks]historyPath
	session       int64
	rx, tx        uint64
	mode          uint8
	profile       string
	started       bool
	wall          int64
	boot, flushed time.Duration
	viewed        [len(historyRanges)]time.Duration
	problem       string
}

func newHistory(file, views string) *history {
	h := &history{file: file, views: views}
	if file != "" {
		if err := h.load(); err != nil {
			log.Printf("Connection history: %v. Starting a new history.", err)
		}
	}
	return h
}

func (s *historyStore) rings() [3][]historyBucket {
	return [3][]historyBucket{s.Hour[:], s.Day[:], s.Week[:]}
}

func slot(ring []historyBucket, index int64) *historyBucket {
	return &ring[index%int64(len(ring))]
}

func add16(a, b uint16) uint16 {
	return uint16(min(uint32(a)+uint32(b), math.MaxUint16))
}

func (l *historyLink) name() string {
	return string(bytes.TrimRight(l.Name[:], "\x00"))
}

// add merges the part of d between deciseconds lo and hi of whole. Times and
// bytes are split by overlap. Measurements and counts go where d ends.
func (b *historyBucket) add(d *historyBucket, lo, hi, whole int64) {
	part := func(v uint64) uint64 { return v*uint64(hi)/uint64(whole) - v*uint64(lo)/uint64(whole) }
	part16 := func(sum, v uint16) uint16 { return add16(sum, uint16(part(uint64(v)))) }
	last := hi == whole
	t, o := &b.Tunnel, &d.Tunnel
	for i := range t.Time {
		t.Time[i] = part16(t.Time[i], o.Time[i])
	}
	t.Rx += part(o.Rx)
	t.Tx += part(o.Tx)
	if last {
		t.PeakRx, t.PeakTx = max(t.PeakRx, o.PeakRx), max(t.PeakTx, o.PeakTx)
	}
	for i := range b.Links {
		l, o := &b.Links[i], &d.Links[i]
		l.Online, l.Degraded, l.Offline = part16(l.Online, o.Online), part16(l.Degraded, o.Degraded), part16(l.Offline, o.Offline)
		l.Rx += part(o.Rx)
		l.Tx += part(o.Tx)
		if !last {
			continue
		}
		l.Downs, l.Probes, l.Late = add16(l.Downs, o.Downs), add16(l.Probes, o.Probes), add16(l.Late, o.Late)
		if o.Measured == 0 {
			continue
		}
		if l.Measured == 0 {
			l.RTTMin, l.MOSMin = o.RTTMin, o.MOSMin
		}
		l.RTTMin, l.MOSMin = min(l.RTTMin, o.RTTMin), min(l.MOSMin, o.MOSMin)
		l.RTTMax, l.JitterMax = max(l.RTTMax, o.RTTMax), max(l.JitterMax, o.JitterMax)
		l.Measured = add16(l.Measured, o.Measured)
		l.RTTSum += o.RTTSum
		l.JitterSum += o.JitterSum
		l.MOSSum += o.MOSSum
	}
}

// spread adds a sample covering start to end (Unix milliseconds) to every range.
func (s *historyStore) spread(d *historyBucket, start, end int64) {
	from, to := start/100, end/100
	if to <= from || from <= 0 {
		return
	}
	for r, ring := range s.rings() {
		width := historyRanges[r].width / 100
		for index := from / width; index*width < to; index++ {
			b := slot(ring, index)
			if b.Index != index {
				*b = historyBucket{Index: index}
			}
			b.add(d, max(from, index*width)-from, min(to, (index+1)*width)-from, to-from)
		}
	}
}

func tenths(ms float64) uint16 {
	return uint16(min(math.Round(ms*10), math.MaxUint16))
}

// A full list drops its oldest link event first. Lanes and dropout counts
// still show those changes, while starts and mode changes are rare.
func (h *history) event(at int64, kind uint8, link int, state uint8) {
	if len(h.events) == historyEvents {
		i := max(slices.IndexFunc(h.events, func(e historyEvent) bool { return e.Link != 0 }), 0)
		h.events = slices.Delete(h.events, i, i+1)
		if i < h.loaded {
			h.loaded--
		}
	}
	h.events = append(h.events, historyEvent{At: at, Kind: kind, Link: uint8(link), State: state})
}

func (h *history) find(name string) int {
	for i := range h.links {
		if h.links[i].Seen != 0 && h.links[i].name() == name {
			return i
		}
	}
	return -1
}

// claim reuses an empty slot or the slot of the link seen longest ago.
func (h *history) claim(name string, now int64, listed *[historyLinks]bool) int {
	oldest := -1
	for i := range h.links {
		if listed[i] {
			continue
		}
		if h.links[i].Seen == 0 {
			oldest = i
			break
		}
		if oldest < 0 || h.links[i].Seen < h.links[oldest].Seen {
			oldest = i
		}
	}
	if oldest >= 0 {
		h.forget(oldest)
		copy(h.links[oldest].Name[:], name)
		h.links[oldest].Seen = now
	}
	return oldest
}

func (h *history) forget(i int) {
	h.links[i], h.paths[i] = historyLink{}, historyPath{}
	for _, store := range []*historyStore{&h.saved, &h.live} {
		for _, ring := range store.rings() {
			for j := range ring {
				ring[j].Links[i] = historyStats{}
			}
		}
	}
	matches := func(e historyEvent) bool { return int(e.Link) == i+1 }
	for _, e := range h.events[:h.loaded] {
		if matches(e) {
			h.loaded--
		}
	}
	h.events = slices.DeleteFunc(h.events, matches)
}

// shift moves this process's records after the wall clock jumps, keeping the
// current clock. Records loaded from the file keep their times.
func (h *history) shift(ms int64) {
	for r, ring := range h.live.rings() {
		n := int64(math.Round(float64(ms) / float64(historyRanges[r].width)))
		if n == 0 {
			continue
		}
		moved := make([]historyBucket, len(ring))
		for _, b := range ring {
			if b.Index != 0 && b.Index+n > 0 {
				b.Index += n
				*slot(moved, b.Index) = b
			}
		}
		copy(ring, moved)
	}
	for i := h.loaded; i < len(h.events); i++ {
		h.events[i].At += ms
	}
	for i := range h.paths {
		if h.paths[i].present {
			h.links[i].Seen += ms
		}
	}
}

// record adds one status sample. boot must include time spent suspended, so a
// difference between it and the wall clock means the clock was set.
func (h *history) record(wall time.Time, boot time.Duration, s historySample) {
	now := wall.UnixMilli()
	step := historyStep
	if h.started {
		step = time.Duration(now-h.wall) * time.Millisecond
		if jump := step - (boot - h.boot); jump.Abs() >= historyJump {
			h.shift(jump.Milliseconds())
			step -= jump
		}
		switch {
		case step < 0:
			step = 0
		case step > historyGap: // After a stall or suspend only the usual interval is known.
			step = historyStep
		}
	}
	h.wall, h.boot = now, boot
	start := now - step.Milliseconds()
	whole := uint16(now/100 - start/100)

	var d historyBucket
	d.Tunnel.Time[s.state] = whole
	if s.session != 0 {
		d.Tunnel.Rx, d.Tunnel.Tx = s.rx, s.tx
		if s.session == h.session && s.rx >= h.rx && s.tx >= h.tx {
			d.Tunnel.Rx, d.Tunnel.Tx = s.rx-h.rx, s.tx-h.tx
		}
	}
	d.Tunnel.PeakRx, d.Tunnel.PeakTx = uint32(min(s.rxRate, math.MaxUint32)), uint32(min(s.txRate, math.MaxUint32))
	h.session, h.rx, h.tx = s.session, s.rx, s.tx
	switch {
	case !h.started:
		h.event(now, eventStart, 0, s.mode)
	case s.profile != h.profile:
		h.event(now, eventServer, 0, s.mode)
	case s.mode != h.mode:
		h.event(now, eventMode, 0, s.mode)
	}
	h.mode, h.profile = s.mode, s.profile

	var listed [historyLinks]bool
	slots := make([]int, len(s.links))
	for j, l := range s.links {
		if slots[j] = h.find(l.name); slots[j] >= 0 {
			listed[slots[j]] = true
		}
	}
	for j, l := range s.links {
		if slots[j] < 0 {
			if slots[j] = h.claim(l.name, now, &listed); slots[j] >= 0 {
				listed[slots[j]] = true
			}
		}
	}
	for j, l := range s.links {
		if i := slots[j]; i >= 0 {
			h.links[i].Seen = now
			h.sampleLink(&d.Links[i], i, l, wall, whole)
		}
	}
	for i := range h.links {
		if h.links[i].Seen != 0 && !listed[i] && now-h.links[i].Seen > historyExpiry.Milliseconds() {
			h.forget(i)
		}
	}
	for i := range h.paths {
		p := &h.paths[i]
		if listed[i] || !p.present {
			continue
		}
		if s.state != tunnelOff {
			d.Links[i].Offline = whole
			if p.online {
				d.Links[i].Downs = 1
				h.event(now, eventDown, i+1, 0)
			}
		}
		p.online = false
	}
	h.live.spread(&d, start, now)
	h.started = true
}

func (h *history) sampleLink(st *historyStats, i int, l historyLinkSample, wall time.Time, whole uint16) {
	now := wall.UnixMilli()
	p := &h.paths[i]
	was := p.online
	p.present, p.online = !l.excluded, l.online && !l.excluded
	if l.excluded {
		return
	}
	if l.device != p.device || l.rx < p.rx || l.tx < p.tx {
		p.rx, p.tx = 0, 0
	}
	st.Rx, st.Tx = l.rx-p.rx, l.tx-p.tx
	p.device, p.rx, p.tx = l.device, l.rx, l.tx
	reconnected := was && l.online && l.reconnects > p.reconnects
	p.reconnects = l.reconnects
	switch {
	case !l.online:
		st.Offline = whole
		p.measured = time.Time{}
		if was {
			st.Downs = 1
			h.event(now, eventDown, i+1, 0)
		}
		return
	case !was:
		h.event(now, eventUp, i+1, 0)
	case reconnected:
		st.Downs = 1
		h.event(now, eventReconnect, i+1, 0)
	}
	q := l.quality
	late := 0
	if q != nil && q.measured.After(p.measured) {
		probes := 1
		if !p.measured.IsZero() {
			probes = min(max(int(q.measured.Sub(p.measured).Round(time.Second)/time.Second), 1), 20)
		}
		late = bits.OnesCount32(q.late & (1<<probes - 1))
		st.Probes, st.Late = uint16(probes), uint16(late)
		p.measured = q.measured
	}
	fresh := q != nil && wall.Sub(q.measured) <= historyFresh
	if fresh {
		mos := uint16(math.Round(q.mos * 100))
		st.Measured, st.MOSMin, st.MOSSum = 1, mos, uint32(mos)
		st.RTTMin, st.RTTMax, st.JitterMax = tenths(l.rtt), tenths(l.rtt), tenths(l.jitter)
		st.RTTSum, st.JitterSum = uint32(st.RTTMin), uint32(st.JitterMax)
	}
	if !fresh || late > 0 || q.mos < historyPoor {
		st.Degraded = whole
	} else {
		st.Online = whole
	}
}

// tick publishes each range three times per bucket, at least once a minute,
// and flushes the file when due.
func (h *history) tick(now int64, boot time.Duration) {
	for r, rng := range historyRanges {
		if h.viewed[r] == 0 || boot-h.viewed[r] >= min(time.Duration(rng.width/3)*time.Millisecond, time.Minute) {
			h.viewed[r] = boot
			h.report(h.writeView(r, now))
		}
	}
	if h.flushed == 0 {
		h.flushed = boot
	}
	if h.file != "" && boot-h.flushed >= historyFlush {
		h.flushed = boot
		h.report(h.save(now))
	}
}

func (h *history) close() {
	if h.file != "" && h.started {
		h.report(h.save(time.Now().UnixMilli()))
	}
}

func (h *history) report(err error) {
	if err == nil {
		h.problem = ""
	} else if err.Error() != h.problem {
		h.problem = err.Error()
		log.Printf("Connection history: %v", err)
	}
}

// snapshot merges the file's records with this process's records. Records
// after now came from a clock that ran ahead, so they are dropped.
func (h *history) snapshot(now int64) *historyData {
	d := &historyData{Links: h.links, Store: h.saved}
	live := h.live.rings()
	for r, ring := range d.Store.rings() {
		for i := range ring {
			if ring[i].Index > now/historyRanges[r].width {
				ring[i] = historyBucket{}
			}
		}
		for i := range live[r] {
			b := &live[r][i]
			if b.Index == 0 {
				continue
			}
			target := slot(ring, b.Index)
			if target.Index < b.Index {
				*target = historyBucket{Index: b.Index}
			}
			if target.Index == b.Index {
				target.add(b, 0, 1, 1)
			}
		}
	}
	n := 0
	for _, e := range h.events {
		if e.At <= now {
			d.Events[n] = e
			n++
		}
	}
	return d
}

func (h *history) save(now int64) error {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	err := binary.Write(z, binary.LittleEndian, historyHeader{historyMagic, historyVersion})
	if err == nil {
		err = binary.Write(z, binary.LittleEndian, h.snapshot(now))
	}
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(h.file), ".history-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// Without a sync, a power cut soon after the rename can leave an empty file on flash.
	if _, err = f.Write(buf.Bytes()); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), h.file)
}

func (h *history) load() error {
	f, err := os.Open(h.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(io.LimitReader(f, 1<<20))
	if err != nil {
		return fmt.Errorf("unreadable file: %w", err)
	}
	var head historyHeader
	if err = binary.Read(z, binary.LittleEndian, &head); err != nil || head.Magic != historyMagic {
		return errors.New("unknown file format")
	}
	if head.Version != historyVersion {
		return fmt.Errorf("unsupported file version %d", head.Version)
	}
	d := new(historyData)
	if err = binary.Read(z, binary.LittleEndian, d); err != nil {
		return fmt.Errorf("truncated file: %w", err)
	}
	// Reading to the end makes gzip verify its checksum and length.
	if n, err := io.Copy(io.Discard, io.LimitReader(z, 1)); n != 0 || err != nil {
		return errors.New("corrupt file")
	}
	h.links, h.saved = d.Links, d.Store
	for _, e := range d.Events {
		if e.At > 0 && int(e.Kind) < len(eventKinds) && e.Kind != 0 && int(e.State) < len(tunnelStates) &&
			(e.Link == 0 || (int(e.Link) <= historyLinks && h.links[e.Link-1].Seen != 0)) {
			h.events = append(h.events, e)
		}
	}
	sort.SliceStable(h.events, func(i, j int) bool { return h.events[i].At < h.events[j].At })
	h.loaded = len(h.events)
	return nil
}

type historyPathView struct {
	Name      string     `json:"name"`
	Online    []float64  `json:"online"`
	Degraded  []float64  `json:"degraded"`
	Offline   []float64  `json:"offline"`
	Downs     []uint16   `json:"downs"`
	RTT       []*float64 `json:"rtt"`
	RTTMin    []*float64 `json:"rttMin"`
	RTTMax    []*float64 `json:"rttMax"`
	Jitter    []*float64 `json:"jitter"`
	JitterMax []*float64 `json:"jitterMax"`
	MOS       []*float64 `json:"mos"`
	MOSMin    []*float64 `json:"mosMin"`
	Late      []*float64 `json:"late"`
	Rx        []uint64   `json:"rx"`
	Tx        []uint64   `json:"tx"`
}

type historyTunnelView struct {
	Time   map[string][]float64 `json:"time"`
	Rx     []uint64             `json:"rx"`
	Tx     []uint64             `json:"tx"`
	PeakRx []uint32             `json:"peakRx"`
	PeakTx []uint32             `json:"peakTx"`
}

type historyEventView struct {
	At    int64  `json:"at"`
	Kind  string `json:"kind"`
	Link  string `json:"link,omitempty"`
	State string `json:"state,omitempty"`
}

type historyView struct {
	Range   string             `json:"range"`
	Width   int64              `json:"width"`
	Start   int64              `json:"start"`
	Updated int64              `json:"updated"`
	Tunnel  historyTunnelView  `json:"tunnel"`
	Paths   []historyPathView  `json:"paths"`
	Events  []historyEventView `json:"events"`
}

func seconds(ds uint16) float64 {
	return float64(ds) / 10
}

func rounded(v float64) *float64 {
	v = math.Round(v*10) / 10
	return &v
}

// view returns one range ending at now with links that have data in it. The
// week lists LinkBond events only, since its lanes show each link's changes.
func (h *history) view(r int, now int64) historyView {
	width := historyRanges[r].width
	saved, live := h.saved.rings()[r], h.live.rings()[r]
	buckets := make([]historyBucket, len(saved))
	first := now/width - int64(len(buckets)) + 1
	for i := range buckets {
		index := first + int64(i)
		for _, ring := range [][]historyBucket{saved, live} {
			if b := slot(ring, index); b.Index == index {
				buckets[i].add(b, 0, 1, 1)
			}
		}
	}
	v := historyView{Range: historyRanges[r].name, Width: width / 1000, Start: first * width / 1000, Updated: now / 1000,
		Tunnel: historyTunnelView{Time: make(map[string][]float64)}, Paths: []historyPathView{}, Events: []historyEventView{}}
	for s, name := range tunnelStates {
		for _, b := range buckets {
			v.Tunnel.Time[name] = append(v.Tunnel.Time[name], seconds(b.Tunnel.Time[s]))
		}
	}
	for _, b := range buckets {
		t := b.Tunnel
		v.Tunnel.Rx, v.Tunnel.Tx = append(v.Tunnel.Rx, t.Rx), append(v.Tunnel.Tx, t.Tx)
		v.Tunnel.PeakRx, v.Tunnel.PeakTx = append(v.Tunnel.PeakRx, t.PeakRx), append(v.Tunnel.PeakTx, t.PeakTx)
	}
	for i := range h.links {
		covered := false
		for _, b := range buckets {
			l := b.Links[i]
			covered = covered || l.Online > 0 || l.Degraded > 0 || l.Offline > 0
		}
		if !covered || h.links[i].Seen == 0 {
			continue
		}
		p := historyPathView{Name: h.links[i].name()}
		for _, b := range buckets {
			l := b.Links[i]
			p.Online, p.Degraded, p.Offline = append(p.Online, seconds(l.Online)), append(p.Degraded, seconds(l.Degraded)), append(p.Offline, seconds(l.Offline))
			p.Downs, p.Rx, p.Tx = append(p.Downs, l.Downs), append(p.Rx, l.Rx), append(p.Tx, l.Tx)
			var rtt, rttMin, rttMax, jitter, jitterMax, mos, mosMin, late *float64
			if n := float64(l.Measured); n > 0 {
				rtt, rttMin, rttMax = rounded(float64(l.RTTSum)/n/10), rounded(float64(l.RTTMin)/10), rounded(float64(l.RTTMax)/10)
				jitter, jitterMax = rounded(float64(l.JitterSum)/n/10), rounded(float64(l.JitterMax)/10)
				mos, mosMin = rounded(float64(l.MOSSum)/n/100), rounded(float64(l.MOSMin)/100)
			}
			if l.Probes > 0 {
				late = rounded(100 * float64(l.Late) / float64(l.Probes))
			}
			p.RTT, p.RTTMin, p.RTTMax = append(p.RTT, rtt), append(p.RTTMin, rttMin), append(p.RTTMax, rttMax)
			p.Jitter, p.JitterMax = append(p.Jitter, jitter), append(p.JitterMax, jitterMax)
			p.MOS, p.MOSMin, p.Late = append(p.MOS, mos), append(p.MOSMin, mosMin), append(p.Late, late)
		}
		v.Paths = append(v.Paths, p)
	}
	sort.Slice(v.Paths, func(i, j int) bool { return v.Paths[i].Name < v.Paths[j].Name })
	events := slices.Clone(h.events)
	sort.SliceStable(events, func(i, j int) bool { return events[i].At < events[j].At })
	for _, e := range events {
		if e.At < first*width || e.At > now || (e.Link != 0 && width >= 3600e3) {
			continue
		}
		ev := historyEventView{At: e.At / 1000, Kind: eventKinds[e.Kind]}
		if e.Link == 0 {
			ev.State = tunnelStates[e.State]
		} else {
			ev.Link = h.links[e.Link-1].name()
		}
		v.Events = append(v.Events, ev)
	}
	v.Events = v.Events[max(0, len(v.Events)-historyShown):]
	return v
}

func (h *history) writeView(r int, now int64) error {
	data, err := json.Marshal(h.view(r, now))
	if err != nil {
		return err
	}
	return writeAtomic(h.views+historyRanges[r].name+".json", data, 0644)
}
