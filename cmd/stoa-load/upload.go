package main

import "sync/atomic"

type cameraEncoding struct {
	paused, sent atomic.Bool
}

type cameraUpload struct {
	told   atomic.Bool
	layers [2]cameraEncoding
}

func (c *cameraUpload) update(track string, layers []bool) {
	if track != "camera" || len(layers) != len(c.layers) {
		return
	}
	for i, active := range layers {
		c.layers[i].paused.Store(!active)
	}
	c.told.Store(true)
}

// takeCameraPublishers counts publishers that sent each camera layer since the last call.
func takeCameraPublishers(stats []*counters) (sent [2]int) {
	for _, c := range stats {
		for i := range c.upload.layers {
			if c.upload.layers[i].sent.Swap(false) {
				sent[i]++
			}
		}
	}
	return sent
}
