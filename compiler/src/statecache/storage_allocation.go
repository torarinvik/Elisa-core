package statecache

import (
	"reflect"
	"sync"
)

// deferredMapWorkers bounds the goroutines that create a graph's maps.
const deferredMapWorkers = 4

// allocateBatchedStorage gives the batched pointers, the batched slices and the
// deferred maps of a large graph their storage before any body is read.
//
// An object ID names exactly one pointer, slice or map, and each allocator
// reads and writes only the slots of its own kind. Without deferred maps the
// two batch allocators run one after the other. With them, pointers and maps
// are allocated on their own goroutines beside the slices, which stay on the
// caller's goroutine because they charge the decoder's budget.
func (d *decoder) allocateBatchedStorage(descriptions []objectDescription, batches []pointerBatch, sliceBatches []sliceBatch, deferredMaps []uint32) error {
	if len(deferredMaps) == 0 {
		if err := d.allocatePointerBatches(descriptions, batches); err != nil {
			return err
		}
		return d.allocateSliceBatches(descriptions, sliceBatches)
	}
	var workers sync.WaitGroup
	var pointerErr error
	workers.Add(1)
	go func() {
		defer workers.Done()
		pointerErr = d.allocatePointerBatches(descriptions, batches)
	}()
	share := (len(deferredMaps) + deferredMapWorkers - 1) / deferredMapWorkers
	for start := 0; start < len(deferredMaps); start += share {
		ids := deferredMaps[start:min(start+share, len(deferredMaps))]
		workers.Add(1)
		go func() {
			defer workers.Done()
			d.makeDeferredMaps(descriptions, ids)
		}()
	}
	sliceErr := d.allocateSliceBatches(descriptions, sliceBatches)
	workers.Wait()
	if pointerErr != nil {
		return pointerErr
	}
	return sliceErr
}

// makeDeferredMaps creates the maps whose type and length the object table
// already validated and charged to the budget.
func (d *decoder) makeDeferredMaps(descriptions []objectDescription, ids []uint32) {
	for _, id := range ids {
		typeID, length, _, _ := d.objectDetails(int(id), descriptions[id])
		d.objects[id] = reflect.MakeMapWithSize(d.registry.types[typeID-1], length)
	}
}
