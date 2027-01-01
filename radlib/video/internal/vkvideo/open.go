//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unsafe"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrUnsupported is wrapped by the errors for videos that this
	// computer's drivers don't decode.
	ErrUnsupported = errs.Unsupported("vulkan video: unsupported")
	// ErrTooLarge is wrapped by the errors for pictures of more than
	// Options.MaxPixels.
	ErrTooLarge = errors.New("vulkan video: too large")
	// ErrData is wrapped by the errors for damaged packets.
	ErrData = errors.New("vulkan video: damaged video")
	// ErrLost is wrapped by the errors after which the decoder is of no more
	// use.
	ErrLost = errors.New("vulkan video: the decoder is lost")
)

// Options are for [Open]. The zero value is good; the rest is for tests.
type Options struct {
	// Name, if not empty, must be part of the device's name.
	Name string
	// Log gets what the driver and Vulkan's layers print.
	Log func(string)
	// Distinct decodes to images of their own even if the driver can show
	// the reference pictures themselves, CopyQueue copies on another queue
	// even if the decode queue can, and NoImport doesn't let the card write
	// into the app's memory.
	Distinct, CopyQueue, NoImport bool
	// KeepOnCard leaves the samples of frames on the card until Frame.Load.
	KeepOnCard bool
	// MaxPixels, if above zero, is the largest area of a picture.
	MaxPixels int
}

// gpu is a graphics card and its driver, as look finds it.
type gpu struct {
	phys       uint64
	name       string
	kind       uint32
	id         [32]byte // see vidframe.Shared
	driver     uint32
	driverInfo string
	decode     int  // the queue family that decodes
	copies     bool // and can copy
	status     bool // and can say how a decode went
	copier     int  // a queue family that copies, or -1
	extensions []string
	caps       capabilities // if the stream is known
	why        error        // why it can't be used
}

const (
	memorySize  = 16 << 30 // address space, not memory: frames of 8K take 100 MB each
	maxDevices  = 64
	maxFamilies = 32
)

// start starts the helper and opens Vulkan there.
func (d *Decoder) start() error {
	p, err := chelper.Start(chelper.Options{Memory: memorySize, Log: d.o.Log})
	if err != nil {
		return err
	}
	d.p, d.b, d.lim = p, p.NewBatch(), openLimits
	d.pool = &pool{p: p}
	lib, err := p.Open("libvulkan.so.1")
	if err != nil {
		return fmt.Errorf("Vulkan's loader isn't installed: %w", err)
	}
	var names []string
	functions(&d.ld, func(name string) (fn, error) { names = append(names, name); return fn{}, nil })
	fs, err := lib.Funcs(names...)
	if err != nil {
		return err
	}
	functions(&d.ld, func(name string) (fn, error) { return fs[slices.Index(names, name)], nil })
	return d.createInstance()
}

func (d *Decoder) createInstance() error {
	b := d.b
	b.Reset()
	vp, version := chelper.New[uint32](b)
	b.Call(d.ld.EnumerateInstanceVersion, uint64(vp)).Check()
	ap, app := chelper.New[applicationInfo](b)
	*app = applicationInfo{ApiVersion: version13, PEngineName: b.String("radgo")}
	ip, info := chelper.New[instanceCreateInfo](b)
	*info = instanceCreateInfo{SType: 1, PApplicationInfo: ap}
	hp, h := chelper.New[uint64](b)
	b.Call(d.ld.CreateInstance, uint64(ip), 0, uint64(hp)).Check()
	if err := d.run(0); err != nil {
		const incompatibleDriver = -9
		var c *chelper.CallError
		if errors.As(err, &c) && c.Result == incompatibleDriver {
			return fmt.Errorf("%w: no driver for Vulkan is installed", ErrUnsupported)
		}
		return err
	}
	if *version < version13 {
		return errors.New("Vulkan's loader is older than 1.3")
	}
	d.instance = *h
	b.Reset()
	err := functions(&d.vk, func(name string) (fn, error) {
		f, err := d.p.NewFunc(name)
		if err == nil {
			b.Call(d.ld.GetInstanceProcAddr, d.instance, uint64(b.String(name))).Into(f)
		}
		return f, err
	})
	if err != nil {
		return err
	}
	return d.run(0)
}

// chooseGPU takes the best card that decodes the stream. s is nil if only the
// codec is known.
func (d *Decoder) chooseGPU(op uint32, s *stream) (*gpu, error) {
	b := d.b
	b.Reset()
	if !d.vk.GetPhysicalDeviceVideoCapabilitiesKHR.Found() {
		return nil, fmt.Errorf("%w: no driver has VK_KHR_video_queue", ErrUnsupported)
	}
	np, n := chelper.New[uint32](b)
	*n = maxDevices
	lp, list := chelper.Slice[uint64](b, maxDevices)
	b.Call(d.vk.EnumeratePhysicalDevices, d.instance, uint64(np), uint64(lp)).Check()
	if err := d.run(0); err != nil {
		return nil, err
	}
	count, err := chelper.Count(n, maxDevices)
	if err != nil {
		return nil, err
	}
	var best *gpu
	var why []string
	for _, phys := range slices.Clone(list[:count]) {
		g, err := d.look(phys, op)
		if err != nil {
			return nil, err
		}
		if g.why == nil && !strings.Contains(g.name, d.o.Name) {
			g.why = errors.New("another name is wanted")
		}
		if g.why == nil && s != nil {
			if g.caps, g.why = d.capabilities(g, s); g.why != nil && !errors.Is(g.why, ErrUnsupported) {
				return nil, g.why
			}
		}
		if g.why == nil {
			if best == nil || d.rank(g) > d.rank(best) {
				best = g
			}
		} else if g.kind != typeCPU {
			why = append(why, fmt.Sprintf("%s: %s", g.name, strings.TrimPrefix(g.why.Error(), ErrUnsupported.Error()+": ")))
		}
	}
	if best == nil {
		if why == nil {
			why = []string{"no graphics card with a Vulkan driver"}
		}
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, strings.Join(why, "; "))
	}
	return best, nil
}

func (d *Decoder) rank(g *gpu) int {
	if id := vidframe.DrawsWith.Load(); d.o.KeepOnCard && id != nil && *id == g.id {
		return 4
	}
	switch g.kind {
	case typeDiscrete:
		return 3
	case typeIntegrated:
		return 2
	case typeCPU:
		return 0
	}
	return 1
}

// look finds out whether a card's driver decodes the codec at all.
func (d *Decoder) look(phys uint64, op uint32) (*gpu, error) {
	const maxExtensions = 1024
	b := d.b
	b.Reset()
	rp, driver := chelper.New[physicalDeviceDriverProperties](b)
	dp, id := chelper.New[physicalDeviceIDProperties](b)
	*id = physicalDeviceIDProperties{SType: 1000071004}
	*driver = physicalDeviceDriverProperties{SType: 1000196000, PNext: dp}
	pp, props := chelper.New[physicalDeviceProperties2](b)
	*props = physicalDeviceProperties2{SType: 1000059001, PNext: rp}
	b.Call(d.vk.GetPhysicalDeviceProperties2, phys, uint64(pp))
	ep, en := chelper.New[uint32](b)
	*en = maxExtensions
	xp, ext := chelper.Slice[extensionProperties](b, maxExtensions)
	b.Call(d.vk.EnumerateDeviceExtensionProperties, phys, 0, uint64(ep), uint64(xp)).Check()
	if err := d.run(0); err != nil {
		return nil, err
	}
	p := &props.Properties
	g := &gpu{
		phys: phys, name: text(p.DeviceName[:]), kind: p.DeviceType, decode: -1, copier: -1,
		driver: driver.DriverID, driverInfo: strings.TrimSpace(text(driver.DriverName[:]) + " " + text(driver.DriverInfo[:])),
	}
	copy(g.id[:16], id.DeviceUUID[:])
	copy(g.id[16:], id.DriverUUID[:])
	n, err := chelper.Count(en, maxExtensions)
	if err != nil {
		return nil, err
	}
	for i := range ext[:n] {
		g.extensions = append(g.extensions, text(ext[i].ExtensionName[:]))
	}
	if p.ApiVersion < version13 {
		g.why = fmt.Errorf("the driver (%s) has no Vulkan 1.3", g.driverInfo)
		return g, nil
	}
	for _, e := range needed(op) {
		if !slices.Contains(g.extensions, e) {
			g.why = fmt.Errorf("the driver (%s) has no %s%s", g.driverInfo, e, g.hint(op))
			return g, nil
		}
	}

	b.Reset()
	qnp, qn := chelper.New[uint32](b)
	*qn = maxFamilies
	qp, families := chelper.Slice[queueFamilyProperties2](b, maxFamilies)
	vp, videos := chelper.Slice[queueFamilyVideoProperties](b, maxFamilies)
	sp, status := chelper.Slice[queueFamilyQueryResultStatusProperties](b, maxFamilies)
	for i := range families {
		status[i] = queueFamilyQueryResultStatusProperties{SType: 1000023016}
		videos[i] = queueFamilyVideoProperties{SType: 1000023012, PNext: at(sp, status, i)}
		families[i] = queueFamilyProperties2{SType: 1000059005, PNext: at(vp, videos, i)}
	}
	b.Call(d.vk.GetPhysicalDeviceQueueFamilyProperties2, phys, uint64(qnp), uint64(qp))
	if err := d.run(0); err != nil {
		return nil, err
	}
	if n, err = chelper.Count(qn, maxFamilies); err != nil {
		return nil, err
	}
	// A family that only copies is a unit of its own, so it is the best to
	// copy on; one that draws is the most likely to be busy.
	best := 0
	for i := range n {
		f := families[i].QueueFamilyProperties
		can := f.QueueFlags
		if f.QueueCount == 0 {
			continue
		}
		if g.decode < 0 && can&queueVideoDecode != 0 && videos[i].VideoCodecOperations&op != 0 {
			g.decode, g.copies, g.status = i, can&queueTransfer != 0, status[i].QueryResultStatusSupport != 0
			continue
		}
		score := 0
		switch {
		case can&queueGraphics != 0:
			score = 1
		case can&queueCompute != 0:
			score = 2
		case can&queueTransfer != 0 && can&^uint32(queueTransfer|0x18) == 0: // sparse binding and protected memory don't matter
			score = 3
		}
		if score > best {
			best, g.copier = score, i
		}
	}
	switch {
	case g.decode < 0:
		g.why = fmt.Errorf("no queue of the driver (%s) decodes %s%s", g.driverInfo, codecName(op), g.hint(op))
	case !g.copies && g.copier < 0:
		g.why = fmt.Errorf("the driver (%s) has no queue that copies", g.driverInfo)
	}
	return g, nil
}

// at returns the address of element i of a slice in shared memory.
func at[T any](p ptr, s []T, i int) ptr { return p + ptr(i)*ptr(unsafe.Sizeof(s[0])) }

// needed are the device extensions for a codec.
func needed(op uint32) []string {
	return []string{"VK_KHR_video_queue", "VK_KHR_video_decode_queue", "VK_KHR_video_decode_" + strings.ToLower(strings.ReplaceAll(codecName(op), ".", ""))}
}

func codecName(op uint32) string {
	return map[uint32]string{opH264: "H.264", opH265: "H.265", opAV1: "AV1", opVP9: "VP9"}[op]
}

// hint says what may help when a driver lacks a codec.
func (g *gpu) hint(op uint32) string {
	video := slices.Contains(g.extensions, "VK_KHR_video_decode_queue")
	mesa := g.driver == driverRADV || g.driver == driverANV
	switch {
	case mesa && video && op&(opH264|opH265) != 0:
		return "; some systems ship Mesa without H.264 and H.265 (on Fedora the package mesa-vulkan-drivers-freeworld of RPM Fusion has them)"
	case video:
		return "; the card's video unit may be too old for it"
	case g.driver == driverRADV:
		return "; Mesa's older versions decode only with RADV_PERFTEST=video_decode in the environment"
	case g.driver == driverANV:
		return "; Mesa decodes on Intel only with ANV_DEBUG=video-decode in the environment"
	case g.driver == driverNVIDIA:
		return "; a driver from 2023 or later has it"
	}
	return ""
}

func (d *Decoder) createDevice(op uint32) error {
	b, g := d.b, d.gpu
	b.Reset()
	mp, mem := chelper.New[physicalDeviceMemoryProperties](b)
	b.Call(d.vk.GetPhysicalDeviceMemoryProperties, g.phys, uint64(mp))
	host, hostProps := chelper.New[physicalDeviceExternalMemoryHostPropertiesEXT](b)
	*hostProps = physicalDeviceExternalMemoryHostPropertiesEXT{SType: 1000178002}
	pp, props := chelper.New[physicalDeviceProperties2](b)
	*props = physicalDeviceProperties2{SType: 1000059001, PNext: host}
	enable := needed(op)
	if slices.Contains(g.extensions, "VK_EXT_external_memory_host") && !d.o.NoImport {
		enable = append(enable, "VK_EXT_external_memory_host")
		b.Call(d.vk.GetPhysicalDeviceProperties2, g.phys, uint64(pp))
	}
	if d.keep = d.o.KeepOnCard && slices.Contains(g.extensions, "VK_KHR_external_memory_fd"); d.keep {
		enable = append(enable, "VK_KHR_external_memory_fd")
	}
	ep, names := chelper.Slice[ptr](b, len(enable))
	for i, s := range enable {
		names[i] = b.String(s)
	}
	v13p, v13 := chelper.New[physicalDeviceVulkan13Features](b)
	*v13 = physicalDeviceVulkan13Features{SType: 53, Synchronization2: 1}
	v12p, v12 := chelper.New[physicalDeviceVulkan12Features](b)
	*v12 = physicalDeviceVulkan12Features{SType: 51, PNext: v13p, TimelineSemaphore: 1}
	next := v12p
	if op == opVP9 {
		vp, v := chelper.New[physicalDeviceVideoDecodeVP9Features](b)
		*v = physicalDeviceVideoDecodeVP9Features{SType: 1000514000, PNext: next, VideoDecodeVP9: 1}
		next = vp
	}
	prio, one := chelper.New[float32](b)
	*one = 1
	families := []int{g.decode}
	if d.copier != g.decode {
		families = append(families, d.copier)
	}
	qp, queues := chelper.Slice[deviceQueueCreateInfo](b, len(families))
	for i, f := range families {
		queues[i] = deviceQueueCreateInfo{SType: 2, QueueFamilyIndex: uint32(f), QueueCount: 1, PQueuePriorities: prio}
	}
	ip, info := chelper.New[deviceCreateInfo](b)
	*info = deviceCreateInfo{
		SType: 3, PNext: next, QueueCreateInfoCount: uint32(len(queues)), PQueueCreateInfos: qp,
		EnabledExtensionCount: uint32(len(enable)), PpEnabledExtensionNames: ep,
	}
	hp, h := chelper.New[uint64](b)
	b.Call(d.vk.CreateDevice, g.phys, uint64(ip), 0, uint64(hp)).Check()
	if err := d.run(0); err != nil {
		return err
	}
	d.dev, d.memory = *h, *mem
	if d.memory.MemoryTypeCount > uint32(len(d.memory.MemoryTypes)) {
		return errors.New("the driver's list of memory types is broken")
	}
	// The blocks of shared memory begin at multiples of 64 KiB.
	align := hostProps.MinImportedHostPointerAlignment
	d.imports = slices.Contains(enable, "VK_EXT_external_memory_host") && align > 0 && align <= 64<<10

	b.Reset()
	err := functions(&d.dv, func(name string) (fn, error) {
		f, err := d.p.NewFunc(name)
		if err == nil {
			b.Call(d.vk.GetDeviceProcAddr, d.dev, uint64(b.String(name))).Into(f)
		}
		return f, err
	})
	if err != nil {
		return err
	}
	if err := d.run(0); err != nil {
		return err
	}
	return d.createQueues()
}

// createQueues makes what lasts as long as the device: for each queue a
// command buffer for every job, and a semaphore that counts them.
func (d *Decoder) createQueues() error {
	b := d.b
	b.Reset()
	var fill []func()
	for i, family := range []int{d.gpu.decode, d.copier} {
		if i == 1 && family == d.gpu.decode {
			break
		}
		q := &d.queues[i]
		qp, queue := chelper.New[uint64](b)
		b.Call(d.dv.GetDeviceQueue, d.dev, uint64(family), 0, uint64(qp))
		cp, pool := chelper.New[commandPoolCreateInfo](b)
		*pool = commandPoolCreateInfo{SType: 39, Flags: 2, QueueFamilyIndex: uint32(family)} // reset each buffer on its own
		pp, poolH := chelper.New[uint64](b)
		b.Call(d.dv.CreateCommandPool, d.dev, uint64(cp), 0, uint64(pp)).Check()
		if err := d.run(0); err != nil { // the next struct has to hold the pool
			return err
		}
		ap, alloc := chelper.New[commandBufferAllocateInfo](b)
		*alloc = commandBufferAllocateInfo{SType: 40, CommandPool: *poolH, CommandBufferCount: maxFlying + 1}
		bp, buffers := chelper.Slice[uint64](b, maxFlying+1)
		b.Call(d.dv.AllocateCommandBuffers, d.dev, uint64(ap), uint64(bp)).Check()
		tp, typ := chelper.New[semaphoreTypeCreateInfo](b)
		*typ = semaphoreTypeCreateInfo{SType: 1000207002, SemaphoreType: semaphoreTimeline}
		sp, sem := chelper.New[semaphoreCreateInfo](b)
		*sem = semaphoreCreateInfo{SType: 9, PNext: tp}
		hp, h := chelper.Slice[uint64](b, 2)
		b.Call(d.dv.CreateSemaphore, d.dev, uint64(sp), 0, uint64(hp)).Check()
		if family == d.copier {
			b.Call(d.dv.CreateSemaphore, d.dev, uint64(sp), 0, uint64(at(hp, h, 1))).Check()
		}
		fill = append(fill, func() {
			q.handle, q.semaphore = *queue, h[0]
			copy(q.buffers[:], buffers)
			d.loader.buffer, d.loader.semaphore = buffers[maxFlying], h[1] // the last queue is the one that copies
		})
	}
	if err := d.run(0); err != nil {
		return err
	}
	for _, f := range fill {
		f()
	}
	return nil
}
