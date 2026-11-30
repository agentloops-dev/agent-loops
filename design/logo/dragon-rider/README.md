# Dragon Rider SEP artwork

Production assets for the approved 14A mark and its cobalt orbit (`#3A78E6`). The two reference vectors come from the artwork spike. The wordmark uses outlines from the repository's Atkinson Hyperlegible Next font. [Artwork spike #7867](https://github.com/agentloops-dev/agent-loops/issues/7867)

![14A wordmark, marks and favicon states on light and dark backgrounds, Dock states and platform masks](review.png)

## Review

- **16 and 24 px.** The simplified profile keeps the head and orbit clear. The standard profile adds the eye and neck detail at 32 px. Use the small mark for sizes below 32 px.
- **One colour.** The near orbit has a transparent seam across the neck. The Mac menu template uses the small profile in black with alpha for system tint. The sheet shows the black template on light and its light equivalent on dark.
- **Status.** Active uses the plain mark. Idle adds a hollow ring. Needs attention adds a filled yellow circle with an exclamation mark. At 16 px the ring and filled circle carry the distinction. The exclamation mark reads more clearly at 24 and 32 px.
- **Masks.** The Mac tile has transparent margins. The iPhone and iPad icon is full bleed and has no alpha. The web maskable mark fits within the central 80% circle. The sheet shows mask previews. Check the final masks and status changes in the clients during integration.

Decided: Reuse the three current status rules and keep the Blob in the Huddle and prompt interactions, because the icon change can preserve how those surfaces already work. Alex can overrule.

## Integration

| Surface | Files in [assets](assets/) |
| --- | --- |
| Mac app icon | `mac-icon-{16,32,64,128,256,512}.png` and `dock-active-1024.png` for the 512 pt @2× slot |
| Mac Dock | `dock-{active,idle,needs-attention}-1024.png` |
| Mac menu bar | `menu-template.svg` as a template image |
| iPhone and iPad | `iphone-ipad-icon-1024.png` for the shared app icon. Keep the existing badge. |
| Web tab | `favicon-{active,idle,needs-attention}.ico` each contains 16, 24 and 32 px images. Size-specific PNGs are also available. |
| Web install | `web-icon-{192,512}.png`, `web-maskable-512.png`, `apple-touch-icon-180.png` |
| Website and docs | `wordmark-{light,dark}.svg`, `site-docs-logo.svg` or `site-docs-logo-256.png`, `favicon-active.ico`, `apple-touch-icon-180.png` |
| Other placements | `mark-{light,dark}[-small].svg` and `mono-{light,dark}[-small].svg` |

Map the current states `happy`, `asleep` and `quizzical` to active, idle and needs attention. Preserve the current order. Needs attention takes priority over active. Idle applies when neither is present. The Dock and tab use the status variants. Use active artwork for static icons.

## Export

From the repository root on macOS, take the build lease to compile the renderer. Then export from the SVG sources under [source](source/).

```sh
swiftc -O design/logo/blob/final/render.swift -o /tmp/dragon-rider-render
python3 design/logo/dragon-rider/export.py /tmp/dragon-rider-render
```
