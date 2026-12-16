// Compile only the input sizes needed by Control. The build has verified
// the original packages against config/pp-ocrv6-small.sha256.
package main

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Foundation -framework CoreML
#include "../cmd/lyo-nodus-ios-ota/live_compute.h"
*/
import "C"

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/encoding/protowire"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("expected staging and model directories")
	}
	stage, target := os.Args[1], os.Args[2]
	out := filepath.Join(stage, "compiled")
	check(os.Mkdir(out, 0700))
	notice := "iOS OTA changes PP-OCRv6 Small input shapes. Operations and weights are unchanged.\n"
	if C.control_has_neural_engine() != 0 {
		notice += "Both models keep two enumerated inputs. The detector defaults to portrait.\n"
		compile(stage, out, "det", shape(1280, 640), shape(640, 640))
		compile(stage, out, "rec", shape(48, 320), shape(48, 160))
	} else {
		notice += "Both models use fixed input dimensions in Core ML and MIL.\n"
		compile(stage, out, "det", shape(640, 640), nil)
		compile(stage, out, "rec", shape(48, 320), nil)
	}
	for _, name := range []string{"characters.txt", "head.bin", "LICENSE.txt"} {
		check(os.Rename(filepath.Join(stage, name), filepath.Join(out, name)))
	}
	check(os.WriteFile(filepath.Join(out, "NOTICE.txt"), []byte(notice), 0600))

	// Publish both networks together. A previous build moves into the
	// staging directory, which build.sh removes when it exits.
	flag := unix.RENAME_EXCL
	if info, err := os.Lstat(target); err == nil && info.IsDir() {
		flag = unix.RENAME_SWAP
	}
	check(unix.RenamexNp(out, target, uint32(flag)))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func shape(height, width uint64) []byte {
	dims := protowire.AppendVarint([]byte{1, 3}, height)
	return protowire.AppendVarint(dims, width)
}

func field(number protowire.Number, data []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, number, protowire.BytesType), data)
}

func compile(stage, out, name string, primary, small []byte) {
	pkg := filepath.Join(stage, name+".mlpackage")
	path := filepath.Join(pkg, "Data", "com.apple.CoreML", "model.mlmodel")
	model, err := os.ReadFile(path)
	check(err)
	// Core ML's Model.proto and FeatureTypes.proto define the path
	// description.input.type.multiArrayType, shape and enumeratedShapes.
	var shapes []byte
	if small != nil {
		shapes = append(field(1, field(1, primary)), field(1, field(1, small))...)
	}
	model = replace(model, []protowire.Number{2, 1, 3, 5}, func(array []byte) []byte {
		array = replace(array, []protowire.Number{1}, func([]byte) []byte { return primary })
		return replace(array, []protowire.Number{21}, func([]byte) []byte { return shapes })
	})
	if small == nil {
		// MIL.proto requires a matching static signature for main(x).
		// mlProgram.functions.value.inputs.type.tensorType.dimensions
		dims := primary
		model = replace(model, []protowire.Number{502, 2, 2, 1, 2, 1, 3}, func([]byte) []byte {
			size, n := protowire.ConsumeVarint(dims)
			if n < 0 {
				log.Fatal("unexpected Core ML input rank")
			}
			dims = dims[n:]
			return field(1, protowire.AppendVarint([]byte{8}, size))
		})
		if len(dims) != 0 {
			log.Fatal("unexpected Core ML input rank")
		}
	}
	check(os.WriteFile(path, model, 0600))
	cmd := exec.Command("xcrun", "coremlcompiler", "compile", pkg, out)
	cmd.Stderr = os.Stderr
	check(cmd.Run())
}

// Keep every unrelated protobuf field byte-for-byte, including unknowns.
func replace(msg []byte, path []protowire.Number, edit func([]byte) []byte) []byte {
	if len(path) == 0 {
		return edit(msg)
	}
	var out []byte
	found := false
	for len(msg) != 0 {
		num, typ, n := protowire.ConsumeField(msg)
		if n < 0 {
			log.Fatal(protowire.ParseError(n))
		}
		if num == path[0] && typ == protowire.BytesType {
			found = true
			_, _, header := protowire.ConsumeTag(msg)
			data, _ := protowire.ConsumeBytes(msg[header:])
			if updated := replace(data, path[1:], edit); updated != nil {
				out = append(out, field(num, updated)...)
			}
		} else {
			out = append(out, msg[:n]...)
		}
		msg = msg[n:]
	}
	if !found {
		log.Fatalf("missing Core ML input field %d", path[0])
	}
	return out
}
