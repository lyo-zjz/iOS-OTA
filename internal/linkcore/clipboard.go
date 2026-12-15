package linkcore

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/pasteboard"
)

const maxInputBytes = 8192

type textBoard interface {
	Get() (map[string]any, error)
	GetText() (string, bool, error)
	SetText(string) error
	Set([]pasteboard.Item) error
}

type clipboardCopy struct {
	count uint64
	items []pasteboard.Item
}

// Keep every representation in order or decline the operation before
// changing anything. Never serialize the user's saved items to the caller.
func fetchCopy(board textBoard) (clipboardCopy, error) {
	fail := coded("clipboard_unavailable", "could not preserve all clipboard items", nil)
	raw, err := board.Get()
	if err != nil {
		return clipboardCopy{}, fail
	}
	if nested, ok := raw["pasteboard"].(map[string]any); ok {
		raw = nested
	}
	meta, _ := raw["metadata"].(map[string]any)
	count, counted := sampleInteger(meta["changeCount"])
	list, listed := raw["items"].([]any)
	if !counted || !listed || len(list) > 16 {
		return clipboardCopy{}, fail
	}
	snapshot := clipboardCopy{count: count}
	budget := 4 << 20
	for _, entry := range list {
		record, _ := entry.(map[string]any)
		data, _ := record["data"].(map[string]any)
		types, _ := record["types"].([]any)
		if len(types) == 0 || len(types) > 64 || len(types) != len(data) {
			return clipboardCopy{}, fail
		}
		item := pasteboard.Item{Data: map[string][]byte{}}
		for _, t := range types {
			uti, _ := t.(string)
			box, _ := data[uti].(map[string]any)
			value, ok := box["data"].([]byte)
			_, dup := item.Data[uti]
			if len(uti) == 0 || len(uti) > 512 || dup || !ok || len(value) > budget || box["isPromised"] == true {
				return clipboardCopy{}, fail
			}
			budget -= len(value)
			item.Types = append(item.Types, uti)
			item.Data[uti] = value
		}
		snapshot.items = append(snapshot.items, item)
	}
	return snapshot, nil
}

func (s clipboardCopy) sameItems(other clipboardCopy) bool {
	return slices.EqualFunc(s.items, other.items, func(a, b pasteboard.Item) bool {
		return slices.Equal(a.Types, b.Types) && maps.EqualFunc(a.Data, b.Data, bytes.Equal)
	})
}

func (s clipboardCopy) isOnlyText(text string) bool {
	if len(s.items) != 1 {
		return false
	}
	data := s.items[0].Data
	if len(data) == 0 {
		return false
	}
	for uti, v := range data {
		if uti != pasteboard.UTIText && uti != pasteboard.UTIPlainText && uti != pasteboard.UTIUTF8PlainText {
			return false
		}
		if string(v) != text {
			return false
		}
	}
	return true
}

func paste(ctx context.Context, board textBoard, value string, send func() error, result *InputResult) (err error) {
	saved, err := fetchCopy(board)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return coded("input_cancelled", "paste cancelled before dispatch", nil)
	}
	if saved.isOnlyText(value) {
		return send()
	}
	// The change counter belongs to this one pasteboard. Only restore a copy
	// while it contains our exact temporary entry and has not changed again.
	result.Restored = new(false)
	writeErr := board.SetText(value)
	temp, err := fetchCopy(board)
	if err != nil || !temp.isOnlyText(value) || temp.count != saved.count+1 {
		return coded("clipboard_changed", "could not confirm ownership of the temporary entry", nil)
	}
	defer func() {
		if result.Outcome != "not_sent" {
			time.Sleep(120 * time.Millisecond)
		}
		current, e := fetchCopy(board)
		if e != nil || current.count != temp.count || !current.sameItems(temp) {
			err = coded("clipboard_changed", "clipboard changed during input", nil)
			return
		}
		if board.Set(saved.items) == nil {
			after, e := fetchCopy(board)
			if e == nil && after.sameItems(saved) {
				*result.Restored = true
				return
			}
		}
		err = coded("clipboard_restore_failed", "could not verify clipboard restoration", nil)
	}()
	if writeErr != nil {
		return coded("clipboard_write_failed", "clipboard write failed", nil)
	}
	if ctx.Err() != nil {
		return coded("input_cancelled", "paste cancelled before dispatch", nil)
	}
	return send()
}

func withClipboard(ctx context.Context, device ios.DeviceEntry, a VideoAction, result *InputResult, send func() error) error {
	// Keep the already-open channel briefly for restoration on client EOF.
	transaction, closeBoard := context.WithTimeout(context.WithoutCancel(ctx), 14*time.Second)
	defer closeBoard()
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(3*time.Second, closeBoard) })
	defer stop()
	board, err := pasteboard.NewWithContext(transaction, device)
	if err != nil {
		return coded("clipboard_unavailable", "could not open the pasteboard service", err)
	}
	defer board.Close()
	if ctx.Err() != nil {
		return coded("input_cancelled", "request cancelled", nil)
	}
	switch a.Action {
	case "type":
		return paste(ctx, board, a.Value, send, result)
	case "clipboard.read":
		s, ok, err := board.GetText()
		if err != nil || !ok || len(s) > maxInputBytes || !utf8.ValidString(s) {
			return coded("clipboard_text_unavailable", "no bounded plain text available", nil)
		}
		result.Text = &s
	case "clipboard.write":
		result.Outcome = "unknown"
		if board.SetText(a.Value) != nil {
			return coded("clipboard_write_failed", "could not confirm clipboard write", nil)
		}
		s, ok, err := board.GetText()
		if err != nil || !ok || s != a.Value {
			return coded("clipboard_verification_failed", "clipboard verification failed", nil)
		}
	default:
		return errInvalidInput
	}
	result.Outcome = "done"
	return nil
}
