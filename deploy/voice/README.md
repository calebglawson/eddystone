# Voice services (dictation and spoken replies)

Two containers run on the server's GPU, each started on the first request and
stopped after 30 idle minutes (freeing GPU memory):

| Service | Image | eddystone-api talks to | Container port |
|---|---|---|---|
| Whisper large-v3-turbo, English, with VAD | `ghcr.io/ggml-org/whisper.cpp:main-cuda-868e55578ea5f69550c046da22aefe11dc6e04c0` | `127.0.0.1:8178` (`whisper_url`) | `127.0.0.1:18178` |
| Kokoro-82M text-to-speech | `ghcr.io/remsky/kokoro-fastapi-gpu:v0.10.0` | `127.0.0.1:8880` (`tts_url`) | `127.0.0.1:18880` |

How the on-demand start works: systemd listens on the Eddystone-facing port
(`eddystone-*.socket`). The first connection starts `eddystone-*-proxy.service`
(`systemd-socket-proxyd --exit-idle-time=30min`), which requires the container
unit. The container unit reports ready only once the model answers, then the
proxy forwards. When the proxy exits after 30 idle minutes, the container
(`StopWhenUnneeded=yes`) stops. eddystone-api never touches Docker.

## Install

`sudo deploy/voice/install.sh` does steps 1-4 below, keeping anything already in place; pass `--config <path>` if your config isn't at `/etc/eddystone/eddystone_config.json`. To run voice on your own computer instead (GPU or CPU, no systemd), use `scripts/setup.sh --voice` from the repo root.

By hand:

1. Docker and the NVIDIA Container Toolkit, so `--gpus all` works:
   `docker run --rm --gpus all ubuntu nvidia-smi` should list the GPU.
2. Models (one time):
   ```sh
   sudo mkdir -p /var/lib/eddystone-voice/whisper && cd /var/lib/eddystone-voice/whisper
   sudo curl -L -o ggml-large-v3-turbo.bin https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo.bin
   sudo curl -L -o ggml-silero-v6.2.0.bin https://huggingface.co/ggml-org/whisper-vad/resolve/main/ggml-silero-v6.2.0.bin
   docker pull ghcr.io/ggml-org/whisper.cpp:main-cuda-868e55578ea5f69550c046da22aefe11dc6e04c0
   docker pull ghcr.io/remsky/kokoro-fastapi-gpu:v0.10.0   # weights are inside the image
   sudo deploy/voice/fetch-voices.sh /var/lib/eddystone-voice/kokoro-voices   # six extra CC0 voices, checksummed
   ```
3. Units:
   ```sh
   sudo cp eddystone-*.socket eddystone-*.service /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now eddystone-whisper.socket eddystone-tts.socket
   ```
4. In `/etc/eddystone/eddystone_config.json`: `"whisper_url": "http://127.0.0.1:8178"`, `"tts_url": "http://127.0.0.1:8880"`, optionally `"tts_voice"`.

## Check

```sh
curl -sL -o /tmp/jfk.wav https://github.com/ggml-org/whisper.cpp/raw/refs/heads/master/samples/jfk.wav
time curl -s 127.0.0.1:8178/inference -F file=@/tmp/jfk.wav -F response_format=json   # first call includes the cold start
time curl -s 127.0.0.1:8880/v1/audio/speech -H 'Content-Type: application/json' \
  -d '{"model":"kokoro","input":"Hello from Eddy.","voice":"af_heart","response_format":"mp3"}' -o /tmp/hello.mp3
nvidia-smi                                   # both containers on the GPU
systemctl status eddystone-whisper.service        # active now; inactive ~30 minutes after the last request
```

Measured on a CPU-only test machine (no GPU): Whisper cold start plus first
transcription of an 11 s clip 35 s, warm 7.7 s; Kokoro cold start about 6 s,
warm 0.2 s for a sentence. Expect the GPU to be much faster; measure with the
commands above.

The browser needs HTTPS for the microphone. Caddy's `tls internal` provides it;
each device must trust Caddy's root certificate once (see `deploy/Caddyfile`).
