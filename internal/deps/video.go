package deps

// The video generation preset's own needs: mlx-video (Apple's MLX running Wan 2.2) and Wan 2.2
// TI2V-5B's weights, already converted to MLX and quantised to 8 bits so it runs in 24 GB. Agents
// make clips with `office-video` (internal/videogen), which other generators can be plugged into.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/kritnambutt/hive-deck/internal/videogen"
)

// mlxVideo is mlx-video at a commit that's been read, so an install gets the same code every time.
const mlxVideo = "git+https://github.com/Blaizzy/mlx-video@87db56a51758fefb748a359b90a5283bb8ba4837"

// wanRepo is the converted weights (Apache-2.0 like Wan 2.2), on Hugging Face.
const wanRepo = "https://huggingface.co/Anes1032/Wan2.2-TI2V-5B-mlx-q8/resolve/" + wanRevision + "/"

// wanRevision is the weights' commit, so a download is the files whose sums are below.
const wanRevision = "9624723c94ddf509832555c45e223a035baa7d1c"

// wanFile is one of the weights' files; Sum is its SHA-256 when known.
type wanFile struct{ Name, Sum string }

var wanFiles = []wanFile{
	{Name: "config.json"},
	{Name: "LICENSE"},
	{Name: "NOTICE"},
	{Name: "vae.safetensors", Sum: "a2d3602f692144facc3d58c56db30820c4400e67d4bb821feff3ea8347629804"},
	{Name: "model.safetensors", Sum: "1140cdfc191673afb562165c4f51802a84c2cfa4427474e91d7eee39b65bb5d8"},
	{Name: "t5_encoder.safetensors", Sum: "e86ee4199903e00a88dcd43583a43a6eb898cef600e38670f222d7e37d163787"},
}

func videoNeeds() []Need {
	mac := []string{"darwin"}
	return []Need{
		{
			ID: "mlx-video", Title: "mlx-video", Feature: "Tools", Kind: KindTool, Pack: "video-generation", OS: mac, After: []string{"uv"},
			Why:   "Runs video models on the Mac's GPU with Apple's MLX: Wan 2.2 makes clips from words or a picture. MIT.",
			Size:  "about 1 GB with Python and its libraries",
			Check: func(e *Env) Found { return look(e, videogen.WanCommand) }, Install: installMlxVideo, Remove: removeMlxVideo,
		},
		{
			ID: "wan22-5b", Title: "Wan 2.2 5B", Feature: "Models", Kind: KindModel, Pack: "video-generation", OS: mac,
			Why:   "Alibaba's open video model: 720p clips of up to 5 seconds, no sound, from words or a first frame. Apache-2.0, converted to MLX at 8 bits by Anes1032. Downloaded once; a stopped download picks up where it left off.",
			Size:  "19.6 GB",
			Check: checkWan, Install: installWan, Remove: removeWan,
		},
	}
}

func installMlxVideo(ctx context.Context, e *Env, j *Job) error {
	if runtime.GOARCH != "arm64" {
		return errors.New("MLX runs on Apple silicon (M1 or newer) only")
	}
	uv := e.Look("uv")
	if uv == "" {
		return errors.New("uv has to be there first")
	}
	j.Step("Installing mlx-video with uv (Python comes with it)")
	return e.Run(ctx, j, "", uv, "tool", "install", "--force", "--python", "3.12", mlxVideo)
}

func removeMlxVideo(e *Env) error {
	uv := e.Look("uv")
	if uv == "" {
		return errors.New("uv isn't there to take it away")
	}
	return e.Run(context.Background(), &Job{}, "", uv, "tool", "uninstall", "mlx-video")
}

func checkWan(e *Env) Found {
	dir := videogen.WanModel(e.DataDir)
	for _, f := range wanFiles {
		if !fileThere(filepath.Join(dir, f.Name)) {
			return Found{Note: "Not downloaded"}
		}
	}
	return Found{OK: true, Where: dir}
}

func installWan(ctx context.Context, e *Env, j *Job) error {
	if e.DataDir == "" {
		return errors.New("this office keeps no data to put it in")
	}
	dir := videogen.WanModel(e.DataDir)
	for i, f := range wanFiles {
		dest := filepath.Join(dir, f.Name)
		if fileThere(dest) {
			continue
		}
		j.Step(fmt.Sprintf("Downloading %s (%d of %d)", f.Name, i+1, len(wanFiles)))
		if err := e.Download(ctx, j, wanRepo+f.Name, dest, f.Sum); err != nil {
			return err
		}
	}
	return nil
}

func removeWan(e *Env) error {
	if e.DataDir == "" {
		return nil
	}
	return os.RemoveAll(videogen.WanModel(e.DataDir))
}
