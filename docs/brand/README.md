# Recapito brand

The Recapito mark is the R of the name standing on a double rule: the ruled line of a receipt register, and the lines an address is written on. It uses the same pine, paper and serif as the default theme of the admin web application, and nothing else: no gradients, shadows or outlines.

## Files

| File | What it is | Use it on |
| --- | --- | --- |
| `recapito-mark.svg` | The mark in pine | Light backgrounds |
| `recapito-mark-dark.svg` | The mark in light green | Dark backgrounds |
| `recapito-wordmark.svg` | The name in pine | Light backgrounds |
| `recapito-wordmark-dark.svg` | The name in light green | Dark backgrounds |
| `recapito-logo.svg` | Mark and name side by side, in pine | Light backgrounds, such as a page heading |
| `recapito-logo-dark.svg` | Mark and name side by side, in light green | Dark backgrounds |
| `recapito-icon.svg` | The app icon: the mark in paper on a pine square | Anywhere the app itself is shown |

To show the logo in a Markdown page that follows the reader's light or dark setting:

```html
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/recapito-logo-dark.svg">
  <img src="docs/brand/recapito-logo.svg" alt="Recapito" height="48">
</picture>
```

## Colours

| Name | Value | Role |
| --- | --- | --- |
| Pine | `#185743` | The mark on light backgrounds; the app icon background |
| Paper | `#F5F0E5` | The mark on the app icon; light page background |
| Light green | `#A9DBBC` | The mark on dark backgrounds |
| Dark paper | `#171F1B` | Dark page background |

## Size and spacing

- The mark reads down to 16 px tall. Below about 24 px its two rules blur into one line and the R carries it.
- Keep clear space around the mark of at least the height of its two rules together.
- Scale the files as they are. Do not stretch, recolour outside the table above, outline or add effects. The one exception is the logo in the top bar of the web and Android apps, which takes the colour of the theme a person chose. The app icon, the browser tab icon and these files stay pine.

## Where the project uses it

The mark's path is copied into three places. When the mark changes, update all three:

- `android/app/src/main/res/drawable/ic_launcher_foreground.xml`: the Android launcher icon foreground, with the background colour in `res/values/ic_launcher.xml`. The same drawable is the monochrome layer for themed icons.
- `web/public/favicon.svg`: the browser tab icon, with the mark larger in its square than in `recapito-icon.svg` so it reads at 16 px.
- `web/src/Brand.tsx`: the mark beside the name in the web header and on the sign-in page. It takes the colour of the text around it.

## Letterforms

The R and the name are outlines of Gelasio Bold, a typeface made to match Georgia's proportions, so the logo sits with the web wordmark set in Georgia. The name uses the web wordmark's tracking of -0.048 em. The files hold outlines, so no font is needed to display them. Gelasio is published under the SIL Open Font License 1.1 by the Gelasio Project Authors.
