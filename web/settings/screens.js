"use strict";
// Screens a TV may have: its size in CSS pixels and its device pixel ratio
// (display scaling). The settings page's TV previews offer them (app.js,
// tvPreview), and tools/uitest/tv-resolutions.js checks the TV page at each:
// one list, so a preview shows a size the TV is tested at. name is the test's
// name for it (make tv-sizes SIZES=<name>); preview: false keeps it out of the
// settings page.
(function (root) {
  const SCREENS = [
    { name: "720p", label: "720p HD (1280 × 720)", w: 1280, h: 720, dpr: 1 },
    { name: "1080p", label: "1080p Full HD (1920 × 1080)", w: 1920, h: 1080, dpr: 1 },
    { name: "1080p-dpr1.25", label: "1080p at 125% scaling", w: 1536, h: 864, dpr: 1.25 },
    { name: "1080p-dpr1.5", label: "1080p at 150% scaling", w: 1280, h: 720, dpr: 1.5 },
    { name: "1440p", label: "1440p QHD (2560 × 1440)", w: 2560, h: 1440, dpr: 1 },
    { name: "4k", label: "4K UHD (3840 × 2160)", w: 3840, h: 2160, dpr: 1 },
    { name: "4k-dpr2", label: "4K at 200% scaling", w: 1920, h: 1080, dpr: 2 },
    { name: "8k", label: "8K (7680 × 4320)", w: 7680, h: 4320, dpr: 1 },
    { name: "16k", label: "16K (15360 × 8640)", w: 15360, h: 8640, dpr: 1, preview: false },
    { name: "ultrawide-3440", label: "Ultrawide (3440 × 1440)", w: 3440, h: 1440, dpr: 1 },
    { name: "ultrawide-5120", label: "Super ultrawide (5120 × 1440)", w: 5120, h: 1440, dpr: 1 },
    { name: "portrait-1080", label: "Portrait 1080p (1080 × 1920)", w: 1080, h: 1920, dpr: 1 },
    { name: "portrait-4k", label: "Portrait 4K (2160 × 3840)", w: 2160, h: 3840, dpr: 1 },
  ];
  if (typeof module === "object" && module.exports) module.exports = SCREENS;
  else root.BWScreens = SCREENS;
})(this);
