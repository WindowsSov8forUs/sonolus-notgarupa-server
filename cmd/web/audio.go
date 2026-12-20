//go:build js && wasm

package main

import (
	"sync"
	"syscall/js"

	"github.com/egoist/mygo/ui"
)

type audioPlayer struct {
	el         js.Value
	playingURL *ui.Signal[string]
	loading    *ui.Signal[bool]
	failedURL  *ui.Signal[string]
	post       func(func())
	seq        uint64
	callbacks  []js.Func
}

func newAudioPlayer() *audioPlayer {
	doc := js.Global().Get("document")
	el := doc.Call("createElement", "audio")
	el.Set("preload", "none")
	p := &audioPlayer{
		el:         el,
		playingURL: ui.NewSignal(""),
		loading:    ui.NewSignal(false),
		failedURL:  ui.NewSignal(""),
	}
	listen := func(event string, fn func()) {
		cb := js.FuncOf(func(js.Value, []js.Value) any {
			if p.post != nil {
				p.post(fn)
			}
			return nil
		})
		p.callbacks = append(p.callbacks, cb)
		el.Call("addEventListener", event, cb)
	}
	listen("playing", func() {
		p.loading.Set(false)
		p.failedURL.Set("")
	})
	listen("ended", func() {
		p.playingURL.Set("")
		p.loading.Set(false)
	})
	listen("error", func() {
		if cur := p.playingURL.Peek(); cur != "" {
			p.loading.Set(false)
			p.failedURL.Set(cur)
			p.playingURL.Set("")
		}
	})
	return p
}

func (p *audioPlayer) setPost(post func(func())) {
	p.post = post
}

// Toggle starts or stops audio playback. It calls play() synchronously so
// mobile browsers (including iOS Safari) treat it as inside the tap gesture.
func (p *audioPlayer) Toggle(src string) {
	if src == "" {
		return
	}
	if p.playingURL.Peek() == src {
		p.Stop()
		return
	}
	p.seq++
	seq := p.seq
	p.failedURL.Set("")
	p.loading.Set(true)
	p.playingURL.Set(src)
	p.el.Set("src", src)
	res := p.el.Call("play")
	if res.Type() == js.TypeObject && !res.IsNull() && res.Get("then").Type() == js.TypeFunction {
		var onFulfill, onReject js.Func
		var once sync.Once
		release := func() {
			once.Do(func() {
				onFulfill.Release()
				onReject.Release()
			})
		}
		onFulfill = js.FuncOf(func(js.Value, []js.Value) any {
			release()
			return nil
		})
		onReject = js.FuncOf(func(js.Value, []js.Value) any {
			release()
			if p.post != nil {
				p.post(func() {
					if p.seq == seq {
						p.loading.Set(false)
						p.failedURL.Set(src)
						p.playingURL.Set("")
					}
				})
			}
			return nil
		})
		res.Call("then", onFulfill, onReject)
	}
}

func (p *audioPlayer) Stop() {
	p.seq++
	p.el.Call("pause")
	if p.el.Get("src").String() != "" {
		p.el.Call("removeAttribute", "src")
		p.el.Call("load")
	}
	p.playingURL.Set("")
	p.loading.Set(false)
	p.failedURL.Set("")
}
