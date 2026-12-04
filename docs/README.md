# Telegram music player

The bot lets you browse music on your Mac from a private Telegram chat. Small tracks play in Telegram. For large tracks, including files over 100 MB, the bot can send a link that streams the original file from your Mac.

## Configure the saved project

Edit `config.json` in the project directory. Your existing settings have been migrated. For a fresh installation, run `cp config.example.json config.json` and `chmod 600 config.json`, then fill in the settings.

| JSON setting | Value |
| --- | --- |
| `bot_token` | Required. The token issued by BotFather. |
| `library_password` | Required. The password listeners enter in a private chat. |
| `music_dir` | Music library path. Defaults to `~/Music`. |
| `stream_url` | Public HTTPS origin from the tunnel. Leave empty for Telegram uploads only. |
| `stream_addr` | Local listener address. Defaults to `127.0.0.1:8080`. |
| `log_level` | Minimum severity: `debug`, `info` (default), `warn`, or `error`. |
| `log_file` | Optional file path. Logs always go to the terminal; a file receives a copy when configured. Relative paths resolve from the launch directory. |

Keep `config.json` private. The project ignores it in Git. Since the previous source contained credentials, use `/revoke` for your bot and replace both secrets in the file. To create a new bot, send `/newbot`, choose a display name and a unique username ending in `bot`, and copy the issued token. [Open BotFather](https://t.me/BotFather)

## Get a public streaming address

1. Install the prerequisites on macOS. The project declares Go 1.26 and uses both FFmpeg and ffprobe.

   ```bash
   brew install go ffmpeg cloudflared
   ```

2. In one Terminal window, start a Cloudflare Quick Tunnel. This gives your Mac a public HTTPS address without router changes or a Cloudflare account.

   ```bash
   cloudflared tunnel --url http://127.0.0.1:8080
   ```

3. Copy the full HTTPS address ending in `.trycloudflare.com` from the output. Keep this window open. Paste the address into `stream_url` in `config.json`. If you change `stream_addr`, point the tunnel at the same listener.

## Run the bot

From the directory containing `config.json`, run:

```bash
go run .
```

Restart the bot after editing the config file.

## Browse and play

1. Open the bot in a private Telegram chat and send `/start`. Send the library password when prompted. The bot attempts to delete the password message and displays the list. Access lasts until the bot restarts. Telegram channels have their own invite-link and membership controls.
2. Use `/list` to reopen the list. The bot recursively indexes MP3 and MP4 files at startup, reads artist and title tags, and falls back to the filename when a title is missing. Restart after adding or renaming files.
3. Tap a song. For Telegram uploads, MP3 files are sent directly and the audio from MP4 files is converted to MP3. When the source or converted audio exceeds 50,000,000 bytes, tap **Stream track** to open the original media in a browser. The stream supports seeking.

Keep the Mac awake with the bot and tunnel running during streaming. Anyone holding a stream link can use it for 24 hours or until the bot restarts. A restarted Quick Tunnel gets a new public address. Update the configured address, restart the bot, unlock the chat, and select the song again.

## Verify playback

Run `go test ./...` from the project directory to check metadata, audio uploads against a mock Telegram endpoint, password access, byte-range requests, and expired or altered links. To check the public route, select a large track from Telegram on a phone using cellular data, tap **Stream track**, and seek forward. Opening the bare tunnel address returns 404 because playback requires a signed track URL.
