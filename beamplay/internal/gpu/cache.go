package gpu

/*
#include "shim.h"
*/
import "C"

import (
	"encoding/binary"
	"unsafe"
)

// ShaderCacheIdentity separates cache formats, libplacebo versions and Vulkan
// driver/device pipeline identities. The libplacebo backend compiles and
// caches the assembled GLSL for both pl_dispatch and direct pl_pass_create.
func (d *Device) ShaderCacheIdentity() string {
	var b [512]C.char
	C.bp_gpu_cache_identity(d.handle, &b[0], C.size_t(len(b)))
	return C.GoString(&b[0])
}

// LoadShaderCache enables bounded in-memory caching, then imports data. Call
// before starting render/picture workers. Empty data enables an empty cache.
func (d *Device) LoadShaderCache(data []byte) bool {
	valid := len(data) == 0 || validShaderCachePayload(data)
	if !valid {
		data = nil // attach an empty cache so normal compilation can repopulate it
	}
	var p *C.uint8_t
	if len(data) > 0 {
		p = (*C.uint8_t)(unsafe.Pointer(&data[0]))
	}
	return C.bp_gpu_cache_load(d.handle, p, C.size_t(len(data))) >= 0 && valid
}

// libplacebo 7.360.1 allocates each object before reading its data. Check
// the v1 stream's native-endian lengths before letting the loader allocate.
func validShaderCachePayload(data []byte) bool {
	const headerSize, entrySize = 16, 24
	if len(data) < headerSize || string(data[:8]) != "pl_cache" ||
		binary.NativeEndian.Uint32(data[8:12]) != 1 {
		return false
	}

	count := binary.NativeEndian.Uint32(data[12:16])
	data = data[headerSize:]
	for range count {
		if len(data) < entrySize {
			return false
		}
		size := binary.NativeEndian.Uint64(data[8:16])
		data = data[entrySize:]
		if size == 0 || size > C.BP_SHADER_CACHE_MAX_OBJECT_SIZE {
			return false
		}
		padded := (size + 3) &^ 3
		if padded > uint64(len(data)) {
			return false
		}
		data = data[padded:]
	}
	return len(data) == 0
}
func (d *Device) ShaderCacheSignature() uint64 { return uint64(C.bp_gpu_cache_signature(d.handle)) }

// SaveShaderCache serializes only after both workers stop. It never writes a
// file or attaches a file callback to shader compilation on a hot thread.
func (d *Device) SaveShaderCache() []byte {
	n := C.bp_gpu_cache_save(d.handle, nil, 0)
	if n == 0 || n > 65*1024*1024 {
		return nil
	}
	b := make([]byte, int(n))
	if C.bp_gpu_cache_save(d.handle, (*C.uint8_t)(unsafe.Pointer(&b[0])), n) != n {
		return nil
	}
	return b
}
