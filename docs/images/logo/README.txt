dbtop logo — SVG package
All text in every file is converted to vector shapes (Chakra Petch, Noto Sans JP,
JetBrains Mono). No <text> elements, no font references: no fonts are needed.
"dark" = for dark backgrounds, "light" = for light backgrounds.

FULL LOGO (icon + wordmark)
  dbtop-logo-color-dark.svg    servers cyan, d pale cyan, b magenta; "db" pale cyan + "top" white
  dbtop-logo-color-light.svg   servers ink, d teal, b crimson; "db" teal + "top" ink
  dbtop-logo-mono-dark.svg     one colour #F2F2F2, "db" Medium + "top" Bold, LEDs cut out
  dbtop-logo-mono-light.svg    one colour #07060D, same construction
  dbtop-logo-glitch-dark.svg   hero/splash version with cyan/magenta offset and glitch slices

  Construction: the "d" ascender spans the icon's full height (top dot to bottom server
  edge), and the icon-to-"d" gap equals the d-to-b gap.

HERO / FULL (self-contained dark panel, 835x386; works on dark and light pages)
  dbtop-logo-full.svg            tiled icon, glitch wordmark, データベース監視 ("database
                                 monitoring") line with 0x07, tagline, scanlines, HUD corners
  dbtop-logo-full-animated.svg   same, with blinking server LEDs and a jittering glitch
                                 slice (CSS animation inside the SVG; plays in browsers,
                                 including when used via <img> or in a GitHub README)

MARK (icon only, no tile)
  dbtop-mark-color-dark.svg / dbtop-mark-color-light.svg
  dbtop-mark-mono-dark.svg  / dbtop-mark-mono-light.svg

APP ICON (chamfered tile, 132x158)
  dbtop-icon-tile-dark.svg     dark tile with cyan edge, for dark backgrounds
  dbtop-icon-tile-light.svg    solid dark tile, no edge, for light backgrounds
  dbtop-icon-32.svg            simplified for 32 px (pixel blocks, 1 LED per server)
  dbtop-icon-16.svg            simplified for 16 px (bars)

Palette (dark): cyan #05D9E8  magenta #FF2A6D  yellow #F9F002  pale cyan #8CEFF6
                ink #07060D  white #F2F2F2  tile #110D22
Palette (light): teal #0E9AA7  crimson #E0115F  ink #07060D  server #141024

Note: the tile is not square (5:6). Places that force a square (GitHub avatar,
favicon.ico) need a square crop.
