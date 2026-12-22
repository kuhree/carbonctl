# The printer's model

These scripts build `web/page/printer.glb`: an Elegoo Centauri Carbon with its CANVAS feeder, modelled from published measurements and photos. Units are millimetres, X right, Y back, Z up. Zero is the G-code's own origin with the nozzle on the plate. The page moves `head` and `nozzle` in X and Y, `gantry` in Y, and `bed` and `bed_carriage` down by Z.

No geometry comes from anyone else's files: OpenCentauri's CAD is GPL-3.0 and was only measured.

To build it, with Baku (`ba`) on europa, from this folder:

```sh
ba --session printer-model script build.js --root "$PWD" --module_paths "$PWD"
ba --session printer-model script check.js --root "$PWD" --module_paths "$PWD"   # no part runs into another, over 102 positions
mv printer.glb ../page/
ba --session printer-model session.shutdown
```

`node --test web/*.test.mjs` checks the parts' names, their zero points and the budget (16,000 triangles, 450 kB). **GUESSED** below marks what was judged from photos.

## Reference key

- [Elegoo original model, specifications, exploded, top, front and rear views](https://www.elegoo.com/products/centauri-carbon) and [manual pp. 1–2](https://elegoo-downloads.oss-us-west-1.aliyuncs.com/tutorials/Centauri%20Carbon/Accompanying/Centauri%20Carbon%20User%20Manual-EN-V1.2.pdf).
- [CANVAS for CC1](https://us.elegoo.com/products/canvas-for-centauri-carbon), [actual CC1 kit, numbered reels and routing](https://wiki.elegoo.com/en/Centauri-carbon/tutorial-for-multicolor-printing).  Glass supplied as its own optional node; the CANVAS STEP omits it.
- [PEI sheet](https://us.elegoo.com/products/pei-plate-for-centauri-carbon); [Tom’s Hardware review](https://www.tomshardware.com/3d-printing/elegoo-centauri-carbon-review) (heater and shroud photos).
- Elegoo repair photos: [head and rails](https://wiki.elegoo.com/en/Centauri-carbon/how-to-replace-the-timing-belt-of-the-print-head), [bed](https://wiki.elegoo.com/en/Centauri-carbon/how-to-replace-the-heated-bed-assembly), [rear auxiliary fan](https://wiki.elegoo.com/en/Centauri-carbon/how-to-replace-the-auxiliary-cooling-fan), [camera](https://wiki.elegoo.com/en/Centauri-carbon/how-to-replace-the-camera).
- [OpenCentauri CAD](https://github.com/OpenCentauri/cad), GPL-3.0: `CC_v150.step` and `CC_CANVAS_step.step`, bounding boxes read with OpenCascade. The numbers after # below are solids of the CANVAS file, those after S of the other.

## Dimension ledger

Origin: GUESSED centring the published 256 × 256 print area within heater #9 gives CAD XY (−310.429,28.831); tip CAD Z 289.025 (#3464; also S3526). Translate fixed measurements by (+310.429,−28.831,−289.025). Moving XY relative to tip (−160.120,161.350); moving bed Z relative to #14 top 119.725. Frame and feeder modules use an intermediate offset of (3.5,16.2,21) so their local centre (128,137) becomes (131.5,153.2). All values rounded; this is not firmware calibration.

| Part | Measured or specified | Representation and estimates |
|---|---|---|
| Body | Elegoo 398 × 404 × 490, print volume 256³; #309–312 40 × 40 × 385 posts, #335/337 top, #338 base, feet #342/346/349/352 Ø31.5 | Model 398 × 404 × 490 incl feet (excl handle and screen); #335 to foot bottom actually 491.775. GUESSED 20 corner cuts, 6 crown bevel, 48 top rim, 56 plinth, exposed post 374, bottom 11.8 of feet visible; adjusted inward faces to clear moving parts. |
| Enclosure | #439 glass 326.25 × 355 × 3; #393 pull 20 × 70 × 18; #3944 sill 328 × 32; S3210 lid 354 × 360 × 3; S3206 lift 70 × 20 × 18 | 326 × 355 door, 297 × 326 clear area GUESSED by border in front photo. 18 × 71 × 18 pull. 354 × 360 lid, 70 × 20 × 17 lift. #3189 side 344 × 385 × 1; #3190 back 337 × 384 × 7. GUESSED trimmed inserts 324 × 374 × 3, 318 × 374 × 3 and floor 381 × 382 × 5 to fit simplified posts and avoid bleed. |
| Screen | #3852/3857 width 125.257, frontmost Y −75.337 CAD. 4.3 inch diagonal per Elegoo | 125 × 77 shell, 95 × 53 face; GUESSED 32° tilt, 13 thick, 4 status columns. |
| Build system | #14 sheet 260 × 276.50 × 0.65; #10 264 × 265.5 × 18.5; #56 support 329 × 294.5 × 11.75 | Sheet depth 276.15, broad off-centre front and narrow rear tabs GUESSED traced by ratios against plate photo. Heater and magnet total depth below surface 19.5. GUESSED 259 square open frame, 162 × 143 cut-out, 9 radius bearing pads reach rod axes. |
| Vertical axes | #1–7 Ø8, nominal lengths 306.5–310; XY in model (−45.5,4.1), (−27.5,−13.8), (308.5,4.1), (290.5,−13.8), (128,310.2), (153,310.2) | Ø8 barrels, visible 284 mm, abbreviated ends GUESSED to clear 256 travel. Smooth rather than threaded. |
| CoreXY | #3191–96 Y rods Ø8 × 350, X rods Ø8 × 360; Y centre X −50.94/314.06 Z63.25; X centre offset Y26.15 Z38.25/88.25; #3793–94 belts 6 high | Ø8 exposed 319 Y and 340 X, centres rounded. GUESSED paired 6 × 1.8 and 6 × 1.6 spans, reduced 23-deep carriage and 18-square motor outlines, no pulley teeth. |
| Tool | S3348 shroud 61.19 × 47 × 103.02, S3346–47 rear shell width 61.77, overall depth 82.51. S3352 rotor 36.4 × 16 × 36.35 at Z48.6 above tip. #3464 nozzle across flats 6; Elegoo 0.4 orifice | 61 × 47 × 102 cover, offset 3.5 to right. GUESSED 32 clear mouth and 20 hub, 26 blades, recess 8.25. 4.45 exposed nozzle tapers to Ø0.4, 126 high incl short tube; CANVAS tall PTFE bundle not attached to moving head. |
| Chamber | #3945–50 rear fan box 238 × 56.5 × 97.5, opening ~76; #4536 chute 51.3 × 94.8 × 143.3 | Fan on rear wall per wiki, right of centre grille Ø72, 234 × 18 × 97 abbreviated duct. Chute grouped with fixed rails, 51 × 61 × 137. GUESSED camera housing 18 × 13 × 30 and Ø10 lens at left front pillar. |
| CANVAS | Elegoo 168 × 68 × 95; #3964 bracket 21.75 × 168 × 99.86; #4017 shell 62.25 × 168 × 88.5 at CAD Y98–266 | 60 × 168 × 95 plus fascia, centre Y153.2; GUESSED 34 pitch ports, 4.4 OD arch tubes and 1.6 strands and routing. Top tubes end at rear rim; no flexible path through lid. |
| Spools | #4450–57 Ø198 × 64.5, loaded Ø191.75 × 56, X centre 373.316, Y −13.831/320.169 and Z14.25/−206.75. Elegoo bore 53–58, width 40–70 | Ø198 × 64.8, Ø190 × 55.8 ring. GUESSED Ø54 bore, Ø102 hub, 4.2 flanges and raised slot proxies. Order 1 upper front, 2 lower front, 3 lower rear, 4 upper rear confirmed by wiki. |

All other construction values in `enclosure.js`, `mechanism.js`, `feeder.js` are **GUESSED**: silhouette corner cuts, mount details, profiles, trim, colours, logo placeholders, offsets for surface separation and omitted clearances are visual choices scaled to the measured envelopes. The nominal printed area is not the outer sheet outline. No moving cable chain, screws' thread forms, detailed fasteners, labels, live screen contents or mechanically working feeder. Slab and tube assemblies include contact ends and are not Boolean-fused manufacturing solids. The GLB default glass is BLEND at 0.28; Workbench previews do not reproduce browser shading.
