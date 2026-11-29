package server

import (
	"container/list"
	"sync"
)

const thumbnailCacheBytes = 32 << 20
const thumbnailCacheEntries = 256

type thumbnailImage struct {
	key         string
	data        []byte
	contentType string
}

type thumbnailCache struct {
	mu    sync.Mutex
	items map[string]*list.Element
	order list.List
	bytes int
}

func (c *thumbnailCache) get(key string) (thumbnailImage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := c.items[key]
	if item == nil {
		return thumbnailImage{}, false
	}
	c.order.MoveToFront(item)
	return item.Value.(thumbnailImage), true
}

func (c *thumbnailCache) put(image thumbnailImage) {
	if len(image.data) > thumbnailCacheBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[string]*list.Element)
	}
	if c.items[image.key] != nil {
		return
	}
	c.items[image.key] = c.order.PushFront(image)
	c.bytes += len(image.data)
	for c.bytes > thumbnailCacheBytes || c.order.Len() > thumbnailCacheEntries {
		oldest := c.order.Back()
		old := oldest.Value.(thumbnailImage)
		delete(c.items, old.key)
		c.bytes -= len(old.data)
		c.order.Remove(oldest)
	}
}
