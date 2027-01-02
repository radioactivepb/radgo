//go:build linux && (amd64 || arm64)

package vaapi

import (
	"fmt"
	"reflect"

	"git.radon.win/radon/radgo/internal/chelper"
)

type fn = chelper.Func

// api has the functions of libva that are used. Each has its name there, with va
// in front.
type api struct {
	Initialize, QueryVendorString, GetConfigAttributes, CreateConfig, DestroyConfig, QuerySurfaceAttributes,
	CreateSurfaces, DestroySurfaces, CreateContext, DestroyContext, CreateBuffer, DestroyBuffer, BeginPicture, RenderPicture,
	EndPicture, SyncSurface, QuerySurfaceStatus, CreateImage, DeriveImage, DestroyImage, GetImage, MapBuffer, UnmapBuffer,
	ExportSurfaceHandle fn
}

// find looks the functions of a up.
func (a *api) find(lib *chelper.Library) error {
	v := reflect.ValueOf(a).Elem()
	names := make([]string, v.NumField())
	for i := range names {
		names[i] = "va" + v.Type().Field(i).Name
	}
	fs, err := lib.Funcs(names...)
	if err != nil {
		return err
	}
	for i, f := range fs {
		v.Field(i).Set(reflect.ValueOf(f))
	}
	return nil
}

// Numbers from va.h and va_drmcommon.h.
const (
	profileH264Main, profileH264High, profileH264ConstrainedBaseline = 6, 7, 13
	profileHEVCMain, profileHEVCMain10                               = 17, 18
	profileVP9Profile0, profileVP9Profile2, profileAV1Profile0       = 19, 21, 32
	profileH264High10                                                = 36

	entrypointVLD = 1

	configRTFormat, configMaxPictureWidth, configMaxPictureHeight = 0, 18, 19
	attribNotSupported                                            = 1 << 31

	rtFormatYUV420, rtFormatYUV42010 = 1, 0x100
	fourccNV12, fourccP010           = 0x3231564E, 0x30313050
	lsbFirst                         = 1

	surfacePixelFormat                 = 1
	surfaceMinWidth, surfaceMaxWidth   = 2, 3
	surfaceMinHeight, surfaceMaxHeight = 4, 5
	surfaceSettable                    = 2
	valueInteger                       = 1

	invalidID   = 1<<32 - 1
	progressive = 1

	bufferPictureParameter, bufferIQMatrix, bufferSliceParameter, bufferSliceData = 0, 1, 4, 5

	surfaceRendering, surfaceReady = 1, 4

	memoryDRMPrime2                        = 0x40000000
	exportReadOnly, exportSeparateLayers   = 1, 4
	pictureInvalid                         = 1
	h264TopField, h264BottomField          = 2, 4
	h264ShortTerm, h264LongTerm            = 8, 16
	hevcLongTerm                           = 8
	hevcStCurrBefore, hevcStCurrAfter      = 0x10, 0x20
	hevcLtCurr                             = 0x40
	statusOperationFailed, statusSuccess   = 1, 0
	statusAllocationFailed                 = 2
	statusDecodingError, statusUnsupported = 0x17, 0x0c
)

// statusError is an error that a function of libva returned.
type statusError struct {
	name   string
	status int32
}

func (e *statusError) Error() string { return fmt.Sprintf("%s returned %#x", e.name, uint32(e.status)) }

// calls collects the results of the calls of a batch. VA-API's errors are
// positive numbers, which don't stop a batch.
type calls struct {
	b    *chelper.Batch
	list []called
}

type called struct {
	name string
	r    chelper.Result
}

func (c *calls) call(f fn, args ...uint64) chelper.Result {
	r := c.b.Call(f, args...)
	c.list = append(c.list, called{f.Name, r})
	return r
}

// err returns the first error, after the batch has run.
func (c *calls) err() error {
	for _, x := range c.list {
		if s := x.r.Int32(); s != statusSuccess {
			return &statusError{x.name, s}
		}
	}
	return nil
}
