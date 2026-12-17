package deps

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

// Homebrew's whisper.cpp leaves its server out (-DWHISPER_BUILD_SERVER=OFF), and whisper.cpp ships
// no ready-made one for the Mac, so the office builds whisper-server from whisper.cpp's own source
// the way Opensky bundles it: one file with the Metal shaders inside, in ~/.local/bin.
const WhisperVersion = "1.9.6"

var (
	whisperURL = "https://github.com/ggml-org/whisper.cpp/archive/refs/tags/v" + WhisperVersion + ".tar.gz"
	// whisperSum is the archive's SHA-256, as Homebrew's formula for the same version pins it.
	whisperSum = "7ab15dc88022d2425ad94dcffd8abbf1b6d7018089b4e48d6b40780738e0b445"
)

func checkWhisper(e *Env) Found {
	if e.Ears != nil {
		if p := e.Ears.Status().Server; p != "" {
			return Found{OK: true, Where: p}
		}
	}
	return look(e, "whisper-server")
}

func installWhisper(ctx context.Context, e *Env, j *Job) error {
	if err := compiler(e); err != nil {
		return err
	}
	cmake := e.Look("cmake")
	if cmake == "" {
		switch {
		case e.Brew() != "":
			if err := e.BrewInstall(ctx, j, "cmake"); err != nil {
				return err
			}
		case e.Look("uv") != "":
			j.Step("uv tool install cmake")
			if err := e.Run(ctx, j, "", e.Look("uv"), "tool", "install", "cmake"); err != nil {
				return err
			}
		default:
			return errors.New("building Whisper takes cmake: install Homebrew first (or cmake yourself)")
		}
		if cmake = e.Look("cmake"); cmake == "" {
			return errors.New("cmake installed, but the office can't find it")
		}
	}

	dir := e.DataDir
	if dir == "" {
		dir = os.TempDir()
	}
	work := filepath.Join(dir, "setup")
	archive := filepath.Join(work, "whisper.cpp-"+WhisperVersion+".tar.gz")
	unpacked := filepath.Join(work, "whisper.cpp-src")
	defer os.RemoveAll(unpacked)

	j.Step("Downloading whisper.cpp " + WhisperVersion)
	if err := e.Download(ctx, j, whisperURL, archive, whisperSum); err != nil {
		return err
	}
	j.Step("Unpacking")
	_ = os.RemoveAll(unpacked)
	if err := Untar(archive, unpacked); err != nil {
		return err
	}
	src := filepath.Join(unpacked, "whisper.cpp-"+WhisperVersion)
	build := filepath.Join(src, "build")

	j.Step("Getting the build ready")
	args := []string{"-S", src, "-B", build, "-DCMAKE_BUILD_TYPE=Release", "-DBUILD_SHARED_LIBS=OFF",
		"-DWHISPER_BUILD_TESTS=OFF", "-DWHISPER_BUILD_EXAMPLES=ON", "-DWHISPER_BUILD_SERVER=ON", "-DWHISPER_SDL2=OFF", "-DWHISPER_BUILD_IS_DEV=OFF"}
	if runtime.GOOS == "darwin" {
		args = append(args, "-DGGML_METAL=ON", "-DGGML_METAL_EMBED_LIBRARY=ON")
	}
	if err := e.Run(ctx, j, src, cmake, args...); err != nil {
		return err
	}
	j.Step("Building whisper-server")
	if err := e.Run(ctx, j, src, cmake, "--build", build, "--config", "Release", "-j", strconv.Itoa(max(2, runtime.NumCPU())), "--target", "whisper-server"); err != nil {
		return err
	}
	j.Step("Putting it in " + e.BinDir())
	if _, err := e.Place(filepath.Join(build, "bin", "whisper-server"), "whisper-server"); err != nil {
		return err
	}
	_ = os.Remove(archive)
	return nil
}

// compiler checks there's a C++ compiler to build with. On a Mac without Apple's command line
// tools, it opens their installer.
func compiler(e *Env) error {
	if runtime.GOOS == "darwin" {
		if exec.Command("/usr/bin/xcode-select", "-p").Run() == nil {
			return nil
		}
		_ = exec.Command("/usr/bin/xcode-select", "--install").Start()
		return errors.New("building Whisper takes Apple's command line tools: their installer just opened, so finish it, then press Install again")
	}
	for _, c := range []string{"c++", "g++", "clang++"} {
		if e.Look(c) != "" {
			return nil
		}
	}
	return errors.New("building Whisper takes a C++ compiler and cmake (sudo apt install build-essential cmake)")
}
