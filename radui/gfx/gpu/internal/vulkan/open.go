//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Options for [Open].
type Options struct {
	// Card is the device number (major and minor, as in stat's Rdev) of
	// one of the card's nodes in /dev/dri. Zero takes the best card there
	// is.
	Card uint64
	// Software allows a driver that is only a program.
	Software bool
	// Name, if not empty, must be part of the device's name.
	Name string
	// Log gets what the driver and Vulkan's layers print.
	Log func(string)

	id    [32]byte // of the card, if not zero
	maker bool     // only to make programs, see there
}

// Device draws with one graphics card. It is a [device.Device].
type Device struct {
	p    *chelper.Process
	vk   instanceAPI
	dv   deviceAPI
	info device.Info
	// The nodes in /dev/dri, zero if unknown.
	primary, render uint64
	id              [32]byte // see vidframe.Shared
	extensions      []string

	instance, phys, dev, queue uint64
	family                     uint32
	memory                     physicalDeviceMemoryProperties
	maxStream                  int
	driver                     uint32
	layouts                    [device.NumFormats][]layout
	lim                        limits
	share                      bool // NewShared works
	borrow                     bool // Planes works
	borrowBufs                 bool // and with dma-bufs
	syncFiles                  bool // frames end with a sync_file; else the helper waits
	pool                       uint64
	setLayout, layout          uint64
	modules                    [device.NumShaders][2]uint64
	tick                       float32 // nanoseconds of the card's clock
	timeMask                   uint64  // the bits that it has
	counts                     bool    // the pixels that are drawn
	options                    Options
	maker                      maker

	errMu  sync.Mutex
	err    error
	ending sync.Once
	ended  chan struct{} // closed when a lost or closed device's helper is gone

	mu        sync.Mutex // held during calls of the driver
	batch     *chelper.Batch
	pipelines map[pipelineKey]uint64
	dummy     *texture // where a draw has no texture
	free      []*frame
	restIn    time.Duration // restAfter, but for tests
	resting   *time.Timer   // until rest, or nil
	flying    []*frame      // submitted, oldest first
	serial    uint64        // of the last submitted frame
	mark      uint64        // see texture.mark
	dying     []dead
	effects   effectLayout
	programs  []*program     // that are made and not freed
	wake      map[any]func() // see Ready; a goroutine will call them unless it is nil
}

var _ device.Device = (*Device)(nil)

// Open starts a helper process, loads Vulkan there and opens a card.
func Open(o Options) (*Device, error) {
	p, err := chelper.Start(chelper.Options{Log: o.Log})
	if err != nil {
		return nil, err
	}
	d := &Device{p: p, batch: p.NewBatch(), pipelines: map[pipelineKey]uint64{}, lim: openLimits, restIn: restAfter, ended: make(chan struct{}), options: o}
	d.maker.of = d
	if err := d.open(o); err != nil {
		d.Close()
		return nil, fmt.Errorf("vulkan: %w", err)
	}
	return d, nil
}

func (d *Device) open(o Options) error {
	lib, err := d.p.Open("libvulkan.so.1")
	if err != nil {
		return err
	}
	fs, err := lib.Funcs(names(d.vk)...)
	if err != nil {
		return err
	}
	functions(&d.vk, func(name string) (fn, error) {
		return fs[slices.IndexFunc(fs, func(f fn) bool { return f.Name == name })], nil
	})
	b := d.p.NewBatch()
	defer b.Free()
	if err := d.createInstance(b); err != nil {
		return err
	}
	if err := d.chooseCard(b, o); err != nil {
		return err
	}
	if err := d.createDevice(b); err != nil {
		return err
	}
	if o.maker {
		if err := d.run(b, 0); err != nil { // which looks the functions up
			return err
		}
		err = d.layEffects()
	} else {
		err = d.createLayouts(b)
	}
	if err != nil {
		return err
	}
	d.lim = cardLimits
	if d.info.Software {
		d.lim = softwareLimits
	}
	return nil
}

func (d *Device) createInstance(b *chelper.Batch) error {
	vp, version := chelper.New[uint32](b)
	b.Call(d.vk.EnumerateInstanceVersion, uint64(vp)).Check()
	ap, app := chelper.New[applicationInfo](b)
	*app = applicationInfo{ApiVersion: version13, PEngineName: b.String("radgo")}
	ip, info := chelper.New[instanceCreateInfo](b)
	*info = instanceCreateInfo{SType: 1, PApplicationInfo: ap}
	hp, h := chelper.New[uint64](b)
	b.Call(d.vk.CreateInstance, uint64(ip), 0, uint64(hp)).Check()
	if err := d.run(b, 0); err != nil {
		return err
	}
	if *version < version13 {
		return errors.New("the Vulkan loader is older than 1.3")
	}
	d.instance = *h
	return nil
}

// card is what chooseCard learns about a device.
type card struct {
	phys            uint64
	name            string
	kind            uint32
	primary, render uint64
	id              [32]byte
	extensions      []string
	family          int
	maxTexture      int
	maxStream       int // bytes that a shader can reach
	dualSource      bool
	counts          bool
	driver          uint32
	tick            float32
	timeBits        uint32
	why             error // why it can't be used
}

const maxCards = 64

func (d *Device) chooseCard(b *chelper.Batch, o Options) error {
	b.Reset()
	np, n := chelper.New[uint32](b)
	*n = maxCards
	lp, list := chelper.Slice[uint64](b, maxCards)
	b.Call(d.vk.EnumeratePhysicalDevices, d.instance, uint64(np), uint64(lp)).Check()
	if err := d.run(b, 0); err != nil {
		return err
	}
	count, err := chelper.Count(n, maxCards)
	if err != nil {
		return err
	}
	var best *card
	why := []error{errors.New("no graphics card can be used")}
	for _, phys := range slices.Clone(list[:count]) {
		c, err := d.look(b, phys)
		if err != nil {
			return err
		}
		switch {
		case c.why != nil:
		case o.Card != 0 && c.primary != o.Card && c.render != o.Card:
			c.why = errors.New("another card is wanted")
		case !o.Software && c.kind == typeCPU:
			c.why = errors.New("not a graphics card")
		case o.id != [32]byte{} && c.id != o.id:
			c.why = errors.New("another card is wanted")
		case !strings.Contains(c.name, o.Name):
			c.why = errors.New("another name is wanted")
		case best == nil || rank(c.kind) > rank(best.kind):
			best = c
			continue
		default:
			continue
		}
		why = append(why, fmt.Errorf("%s: %w", c.name, c.why))
	}
	if best == nil {
		return errors.Join(why...)
	}
	d.phys, d.family, d.primary, d.render = best.phys, uint32(best.family), best.primary, best.render
	d.extensions = best.extensions
	d.info = device.Info{Name: best.name, Software: best.kind == typeCPU, MaxTexture: best.maxTexture, DualSource: best.dualSource, Card: best.id, Node: best.render}
	d.maxStream, d.driver = best.maxStream, best.driver
	d.tick, d.timeMask, d.counts = best.tick, 1<<best.timeBits-1, best.counts
	return d.findFormats(b)
}

// findFormats notes the formats that the card can't read in a shader.
func (d *Device) findFormats(b *chelper.Batch) error {
	b.Reset()
	var props [device.NumFormats]*formatProperties2
	for f := range props {
		var p ptr
		p, props[f] = chelper.New[formatProperties2](b)
		props[f].SType = 1000059002
		b.Call(d.vk.GetPhysicalDeviceFormatProperties2, d.phys, uint64(formats[f]), uint64(p))
	}
	if err := d.run(b, 0); err != nil {
		return err
	}
	for f, p := range props {
		need := uint32(0x1 | 0x4000 | 0x8000) // VK_FORMAT_FEATURE_SAMPLED_IMAGE_BIT, TRANSFER_SRC, TRANSFER_DST
		if device.Format(f) == device.RGBA16F {
			need |= 0x80 | 0x1000 // COLOR_ATTACHMENT, SAMPLED_IMAGE_FILTER_LINEAR
		}
		if optimal := p.FormatProperties[1]; optimal&need != need {
			d.info.Missing |= 1 << f
		}
	}
	if d.info.Has(device.RGBA16F) && d.timeMask != 0 && d.tick > 0 && d.counts {
		d.info.Programs = device.SPIRV
	}
	return nil
}

func rank(kind uint32) int {
	switch kind {
	case typeDiscrete:
		return 3
	case typeIntegrated:
		return 2
	case typeCPU:
		return 0
	}
	return 1
}

// deviceNumber packs a device number as stat does.
func deviceNumber(major, minor uint64) uint64 {
	return major&0xfff<<8 | major&^0xfff<<32 | minor&0xff | minor&^0xff<<12
}

func (d *Device) look(b *chelper.Batch, phys uint64) (*card, error) {
	const maxExtensions, maxFamilies = 1024, 32
	b.Reset()
	dp, drm := chelper.New[physicalDeviceDrmPropertiesEXT](b)
	drm.SType = 1000353000
	idp, id := chelper.New[physicalDeviceIDProperties](b)
	*id = physicalDeviceIDProperties{SType: 1000071004, PNext: dp}
	rp, driver := chelper.New[physicalDeviceDriverProperties](b)
	*driver = physicalDeviceDriverProperties{SType: 1000196000, PNext: idp}
	pp, props := chelper.New[physicalDeviceProperties2](b)
	*props = physicalDeviceProperties2{SType: 1000059001, PNext: rp}
	b.Call(d.vk.GetPhysicalDeviceProperties2, phys, uint64(pp))
	v13p, v13 := chelper.New[physicalDeviceVulkan13Features](b)
	v13.SType = 53
	fp, features := chelper.New[physicalDeviceFeatures2](b)
	*features = physicalDeviceFeatures2{SType: 1000059000, PNext: v13p}
	b.Call(d.vk.GetPhysicalDeviceFeatures2, phys, uint64(fp))
	ep, en := chelper.New[uint32](b)
	*en = maxExtensions
	xp, ext := chelper.Slice[extensionProperties](b, maxExtensions)
	b.Call(d.vk.EnumerateDeviceExtensionProperties, phys, 0, uint64(ep), uint64(xp)).Check()
	qnp, qn := chelper.New[uint32](b)
	*qn = maxFamilies
	qp, families := chelper.Slice[queueFamilyProperties](b, maxFamilies)
	b.Call(d.vk.GetPhysicalDeviceQueueFamilyProperties, phys, uint64(qnp), uint64(qp))
	if err := d.run(b, 0); err != nil {
		return nil, err
	}
	p := &props.Properties
	c := &card{
		phys: phys, name: text(p.DeviceName[:]), kind: p.DeviceType, family: -1,
		maxTexture: int(min(p.Limits.MaxImageDimension2D, math.MaxInt16)), // instances have 16 bits
		maxStream:  int(p.Limits.MaxStorageBufferRange),
		dualSource: features.Features.DualSrcBlend != 0,
		counts:     features.Features.OcclusionQueryPrecise != 0,
		driver:     driver.DriverID,
	}
	copy(c.id[:16], id.DeviceUUID[:])
	copy(c.id[16:], id.DriverUUID[:])
	n, err := chelper.Count(en, maxExtensions)
	if err != nil {
		return nil, err
	}
	for i := range ext[:n] {
		c.extensions = append(c.extensions, text(ext[i].ExtensionName[:]))
	}
	if slices.Contains(c.extensions, "VK_EXT_physical_device_drm") {
		if drm.HasPrimary != 0 {
			c.primary = deviceNumber(uint64(drm.PrimaryMajor), uint64(drm.PrimaryMinor))
		}
		if drm.HasRender != 0 {
			c.render = deviceNumber(uint64(drm.RenderMajor), uint64(drm.RenderMinor))
		}
	}
	if n, err = chelper.Count(qn, maxFamilies); err != nil {
		return nil, err
	}
	const graphics = 1
	c.family = slices.IndexFunc(families[:n], func(f queueFamilyProperties) bool { return f.QueueFlags&graphics != 0 })
	if c.tick = p.Limits.TimestampPeriod; c.family >= 0 {
		c.timeBits = families[c.family].TimestampValidBits
	}
	switch {
	case p.ApiVersion < version13 || v13.DynamicRendering == 0:
		c.why = errors.New("no Vulkan 1.3")
	case !slices.Contains(c.extensions, "VK_KHR_push_descriptor"):
		c.why = errors.New("no VK_KHR_push_descriptor")
	case c.family < 0:
		c.why = errors.New("it can't draw")
	}
	return c, nil
}

func text(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	return strings.ToValidUTF8(s, "\uFFFD")
}

func (d *Device) createDevice(b *chelper.Batch) error {
	b.Reset()
	mp, mem := chelper.New[physicalDeviceMemoryProperties](b)
	b.Call(d.vk.GetPhysicalDeviceMemoryProperties, d.phys, uint64(mp))
	enable := []string{"VK_KHR_push_descriptor"}
	sp, sem := chelper.New[externalSemaphoreProperties](b)
	sem.SType = 1000076001
	if slices.Contains(d.extensions, "VK_KHR_external_semaphore_fd") {
		enable = append(enable, "VK_KHR_external_semaphore_fd")
		ip, info := chelper.New[physicalDeviceExternalSemaphoreInfo](b)
		*info = physicalDeviceExternalSemaphoreInfo{SType: 1000076000, HandleType: syncFD}
		b.Call(d.vk.GetPhysicalDeviceExternalSemaphoreProperties, d.phys, uint64(ip), uint64(sp))
	}
	share := !slices.ContainsFunc(shareExtensions, func(s string) bool { return !slices.Contains(d.extensions, s) })
	if share {
		enable = append(enable, shareExtensions...)
	}
	const memoryFD = "VK_KHR_external_memory_fd"
	d.borrow = slices.Contains(d.extensions, memoryFD)
	if d.borrow && !share { // it is one of shareExtensions
		enable = append(enable, memoryFD)
	}
	np, list := chelper.Slice[ptr](b, len(enable))
	for i, s := range enable {
		list[i] = b.String(s)
	}
	v13p, v13 := chelper.New[physicalDeviceVulkan13Features](b)
	*v13 = physicalDeviceVulkan13Features{SType: 53, DynamicRendering: 1}
	fp, features := chelper.New[physicalDeviceFeatures](b)
	features.RobustBufferAccess = 1 // a wrong number in a paint must not reach other memory
	if d.info.DualSource {
		features.DualSrcBlend = 1
	}
	if d.info.Programs != device.NoPrograms {
		features.OcclusionQueryPrecise = 1
	}
	prio, one := chelper.New[float32](b)
	*one = 1
	qp, queue := chelper.New[deviceQueueCreateInfo](b)
	*queue = deviceQueueCreateInfo{SType: 2, QueueFamilyIndex: d.family, QueueCount: 1, PQueuePriorities: prio}
	ip, info := chelper.New[deviceCreateInfo](b)
	*info = deviceCreateInfo{
		SType: 3, PNext: v13p, QueueCreateInfoCount: 1, PQueueCreateInfos: qp,
		EnabledExtensionCount: uint32(len(enable)), PpEnabledExtensionNames: np, PEnabledFeatures: fp,
	}
	hp, h := chelper.New[uint64](b)
	b.Call(d.vk.CreateDevice, d.phys, uint64(ip), 0, uint64(hp)).Check()
	if err := d.run(b, 0); err != nil {
		return err
	}
	d.dev, d.memory = *h, *mem
	if d.memory.MemoryTypeCount > uint32(len(d.memory.MemoryTypes)) {
		return errors.New("the driver's list of memory types is broken")
	}
	d.syncFiles = sem.ExternalSemaphoreFeatures&exportable != 0
	d.share = share && d.syncFiles
	d.borrowBufs = share

	return functions(&d.dv, func(name string) (fn, error) {
		f, err := d.p.NewFunc(name)
		if err == nil {
			b.Call(d.vk.GetDeviceProcAddr, d.dev, uint64(b.String(name))).Into(f)
		}
		return f, err
	})
}

func (d *Device) createLayouts(b *chelper.Batch) error {
	// The calls that look the functions up are still in the batch.
	if err := d.run(b, 0); err != nil {
		return err
	}
	b.Reset()
	qp, queue := chelper.New[uint64](b)
	b.Call(d.dv.GetDeviceQueue, d.dev, uint64(d.family), 0, uint64(qp))

	cp, pool := chelper.New[commandPoolCreateInfo](b)
	*pool = commandPoolCreateInfo{SType: 39, Flags: 2, QueueFamilyIndex: d.family} // reset each buffer on its own
	poolP, poolH := chelper.New[uint64](b)
	b.Call(d.dv.CreateCommandPool, d.dev, uint64(cp), 0, uint64(poolP)).Check()

	// Binding 0 and 1 are the instances and the paints, 2 and up the
	// textures.
	bp, binds := chelper.Slice[descriptorSetLayoutBinding](b, 2+device.Slots)
	for i := range binds {
		binds[i] = descriptorSetLayoutBinding{
			Binding: uint32(i), DescriptorType: descriptorStorageBuffer, DescriptorCount: 1,
			StageFlags: shaderVertex | shaderFragment,
		}
		if i >= 2 {
			binds[i].DescriptorType, binds[i].StageFlags = descriptorSampledImage, shaderFragment
		}
	}
	sp, set := chelper.New[descriptorSetLayoutCreateInfo](b)
	*set = descriptorSetLayoutCreateInfo{SType: 32, Flags: pushDescriptor, BindingCount: uint32(len(binds)), PBindings: bp}
	setP, setH := chelper.New[uint64](b)
	b.Call(d.dv.CreateDescriptorSetLayout, d.dev, uint64(sp), 0, uint64(setP)).Check()
	rp, push := chelper.New[pushConstantRange](b)
	*push = pushConstantRange{StageFlags: shaderVertex | shaderFragment, Size: pushSize}
	lp, layout := chelper.New[pipelineLayoutCreateInfo](b)
	*layout = pipelineLayoutCreateInfo{SType: 30, SetLayoutCount: 1, PSetLayouts: setP, PushConstantRangeCount: 1, PPushConstantRanges: rp}
	layP, layH := chelper.New[uint64](b)
	b.Call(d.dv.CreatePipelineLayout, d.dev, uint64(lp), 0, uint64(layP)).Check()

	var handles [device.NumShaders][2]*uint64
	for i, s := range shaders {
		for j, name := range s {
			code, err := compiled.ReadFile("shaders/" + name + ".spv")
			if err != nil {
				return err
			}
			mp, m := chelper.New[shaderModuleCreateInfo](b)
			*m = shaderModuleCreateInfo{SType: 16, CodeSize: uint64(len(code)), PCode: b.Bytes(code)}
			var hp ptr
			hp, handles[i][j] = chelper.New[uint64](b)
			b.Call(d.dv.CreateShaderModule, d.dev, uint64(mp), 0, uint64(hp)).Check()
		}
	}
	if err := d.run(b, 0); err != nil {
		return err
	}
	d.queue, d.pool, d.setLayout, d.layout = *queue, *poolH, *setH, *layH
	for i := range handles {
		d.modules[i] = [2]uint64{*handles[i][0], *handles[i][1]}
	}
	t, err := d.newTexture(device.BGRA8, 1, 1, false)
	if err != nil {
		return err
	}
	d.dummy = t
	for _, k := range usualPipelines(d.info.DualSource, device.BGRA8) {
		if _, err := d.pipeline(b, k); err != nil {
			return err
		}
	}
	return nil
}

// Info returns what is known about the card.
func (d *Device) Info() device.Info { return d.info }

// Card returns the numbers of the card's nodes in /dev/dri, or zeros.
func (d *Device) Card() (primary, render uint64) { return d.primary, d.render }

// Err returns why the device is lost, or nil.
func (d *Device) Err() error {
	d.errMu.Lock()
	defer d.errMu.Unlock()
	if d.err == nil {
		if d.err = d.p.Err(); d.err != nil {
			d.end() // the helper ended by itself
		}
	}
	return d.err
}

// Grown returns how many bytes the driver keeps for the frames sent so far.
// It gives them back only when the device is closed.
//
// NVIDIA's driver keeps 32 bytes for each vkQueueSubmit that has a command
// buffer and exports a sync_file, measured with version 620.85.02 over
// millions of frames (#650). At 60 frames a second that is 7 MB an hour.
func (d *Device) Grown() int64 {
	if d.driver != nvidiaDriver {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return int64(d.serial) * 32
}

// nvidiaDriver is VK_DRIVER_ID_NVIDIA_PROPRIETARY.
const nvidiaDriver = 4

// Lost returns a channel that is closed when the helper has ended, which is
// how a card is lost between frames.
func (d *Device) Lost() <-chan struct{} { return d.p.Done() }

// fail makes the device lost.
func (d *Device) fail(err error) error {
	d.errMu.Lock()
	defer d.errMu.Unlock()
	if d.err == nil {
		d.err = fmt.Errorf("vulkan: %w", err)
		d.end()
	}
	return d.err
}

// end ends the helper of a device that is lost or closed, and with it all
// that the driver holds, the card's memory too: nobody may call Close for
// a long time. It has a goroutine of its own, since this can take a while
// and the caller may hold d.mu.
func (d *Device) end() {
	d.ending.Do(func() {
		go func() {
			defer close(d.ended)
			d.maker.close()
			d.p.Close() // cuts off a call that is running, which holds d.mu
			d.mu.Lock()
			defer d.mu.Unlock()
			for _, f := range d.flying {
				f.ticket.finish()
				f.release()
			}
			for _, f := range d.free {
				f.release()
			}
			d.flying, d.free, d.dying = nil, nil, nil
			if d.resting != nil {
				d.resting.Stop()
			}
			d.batch.Free()
		}()
	})
}

var errClosed = errors.New("the device is closed")

// Lose makes the device lost, as when the driver crashes. It is for tests.
func (d *Device) Lose(err error) { d.fail(err) }

// Close ends the helper process, and with it all that the driver holds. It
// cuts off a call that is running.
func (d *Device) Close() {
	d.fail(errClosed)
	<-d.ended
}
