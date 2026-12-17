# Video generation

Agents make short video clips from words, or from a first frame, with `office-video`. The same
command works whatever makes the clip: Wan 2.2 5B on the Mac comes with the office, and any other
generator plugs in as a command, so a paid service can be added later without changing anything
else.

## Wan 2.2 5B on the Mac

**Settings › Marketplace › Video generation** installs it (a Mac with Apple silicon; 24 GB of memory
is enough): uv, [mlx-video](https://github.com/Blaizzy/mlx-video) (Apple's MLX running Wan, MIT),
Wan 2.2 TI2V-5B's weights converted to MLX at 8 bits (19.6 GB, Apache-2.0, kept in
`~/agent-office/.agent-office/models/wan2.2-ti2v-5b-mlx-q8`), ffmpeg, and a skill that teaches
agents to plan shots, write prompts and join clips. The first clip also fetches Wan's tokenizer
(a few MB) from Hugging Face.

It makes 720p clips of up to 5 seconds, without sound, free and offline. A clip takes minutes:
agents draft with `--quality draft` first and make the keeper with `normal` or `best`. Removing the
preset's items takes the weights and mlx-video away again.

## The command

Every worker has `office-video` (in `~/agent-office/.agent-office/bin`, like the other office
commands), and `agent-office office-video` is the same from a terminal:

```sh
office-video list                       # the generators; → marks the one in use, and what each is missing
office-video use <id>                   # use that one from now on
office-video generate --prompt "a cat on a tin roof at dusk, slow push in" --out shots/01.mp4 \
  [--image first-frame.png] [--seconds 3.4] [--size 1280x704] [--quality draft|normal|best] \
  [--seed 42] [--negative "…"] [--with <id>]
```

`--size` is `WIDTHxHEIGHT`, each a multiple of 32 between 256 and 1920 (`704x1280` stands up).
`--seconds` is at most 5; longer videos are several clips joined with ffmpeg.

## Plugging in another generator

Generators other than Wan go in `~/agent-office/.agent-office/video.json`, as the command that makes
one clip:

```json
{
  "use": "my-veo",
  "generators": [
    {"id": "my-veo", "title": "Veo with my own key", "fps": 24,
     "command": ["/usr/local/bin/veo-clip", "--prompt", "{prompt}", "--image", "{image}", "--out", "{out}"]}
  ]
}
```

An argument can use `{prompt}`, `{negative}`, `{image}`, `{out}`, `{width}`, `{height}`, `{seconds}`,
`{frames}` (always 4n+1), `{seed}` and `{steps}`. An argument that is only a placeholder with
nothing in it (no `--image` given, say) is left out together with the flag before it. A generator
with the id `wan22-5b` replaces the built-in one. `use` is the one agents get; without it, the first
one that's ready.

Google AI Pro's Veo is only in Google's own apps (Flow and Gemini), with no API, so the office
doesn't drive it. Veo or Gemini Omni through the Gemini API or Vertex AI cost money per second and
would be plugged in here with your own key.
