// Only the base map talks to OpenFreeMap. The pin, accuracy and nearby
// purchases stay in the local overlay and never become provider features.
const origin = 'https://tiles.openfreemap.org';
function tileRequest(url) {
  if (new URL(url).origin !== origin) throw new Error('Unexpected map source');
  return {url, credentials: 'omit', referrerPolicy: 'no-referrer'};
}

// Keep this view legible at pump scale. Include service roads and named
// fuel stops, leaving other points of interest out of the way.
function streetStyle(dark) {
  const ground = dark ? '#20242a' : '#edece6';
  const road = dark ? '#63707e' : '#ffffff';
  const edge = dark ? '#11151a' : '#c4c6c4';
  const label = dark ? '#f1f4f7' : '#333b44';
  const width = ['match', ['get', 'class'],
    ['motorway', 'trunk', 'primary', 'secondary', 'tertiary'], 13, 'minor', 9, 'service', 5, 2];
  const roads = (id, color, extra) => ({
    id, type: 'line', source: 'streets', 'source-layer': 'transportation',
    filter: ['all', ['==', ['geometry-type'], 'LineString'],
      ['match', ['get', 'class'], ['rail', 'transit', 'ferry', 'aerialway'], false, true]],
    layout: {'line-cap': 'round', 'line-join': 'round'},
    paint: {'line-color': color, 'line-width': ['interpolate', ['exponential', 2], ['zoom'],
      14, ['+', extra, ['*', width, .25]], 18, ['+', extra, ['*', width, 2.5]]]}
  });
  const names = {
    'text-font': ['Noto Sans Regular'], 'text-field': ['get', 'name'], 'text-size': 12
  };
  const text = {'text-color': label, 'text-halo-color': ground, 'text-halo-width': 1.5};
  return {
    version: 8,
    sources: {streets: {type: 'vector', url: origin + '/planet'}},
    glyphs: origin + '/fonts/{fontstack}/{range}.pbf',
    layers: [
      {id: 'ground', type: 'background', paint: {'background-color': ground}},
      {id: 'green', type: 'fill', source: 'streets', 'source-layer': 'landcover',
        filter: ['match', ['get', 'class'], ['wood', 'grass'], true, false],
        paint: {'fill-color': dark ? '#243d36' : '#cce1c7'}},
      {id: 'water', type: 'fill', source: 'streets', 'source-layer': 'water',
        paint: {'fill-color': dark ? '#203e54' : '#afcfdf'}},
      {id: 'buildings', type: 'fill', source: 'streets', 'source-layer': 'building',
        paint: {'fill-color': dark ? '#393f47' : '#d5d3cd', 'fill-outline-color': edge}},
      roads('edges', edge, 2), roads('roads', road, 0),
      {id: 'streets', type: 'symbol', source: 'streets', 'source-layer': 'transportation_name',
        layout: {...names, 'symbol-placement': 'line'}, paint: text},
      {id: 'fuel', type: 'symbol', source: 'streets', 'source-layer': 'poi',
        filter: ['==', ['get', 'class'], 'fuel'], layout: {...names, 'text-offset': [0, 1.7]}, paint: text}
    ]
  };
}

// MapLibre's north-up Mercator world is 512 CSS pixels at zoom zero.
// Match the overlay's ground width at the pin, including after a resize.
function camera(container, {latitude, longitude}, meters) {
  const circumference = 40075016.686 * Math.cos(latitude * Math.PI / 180);
  return {center: [longitude, latitude], zoom: Math.log2(circumference * container.clientWidth / (512 * meters))};
}

export function streetMap(paint, signal) {
  const container = document.createElement('div');
  container.className = 'streets';
  container.inert = true;
  const system = matchMedia('(prefers-color-scheme: dark)');
  let view, position, width, map, night, loading, failed;
  const resize = new ResizeObserver(() => sync(true));

  function display(ready) {
    if (!view) return;
    view.classList.toggle('mapped', ready);
    paint(view, ready);
  }

  function release() {
    resize.disconnect();
    display(false);
    view = null;
    const old = map;
    map = null;
    old?.remove();
    container.remove();
    container.replaceChildren();
  }

  // A failed tile or missing WebGL must leave the local editor usable.
  // Leave the renderer off during pointer movement until a new fix.
  function fallback() {
    failed = true;
    release();
  }

  async function start() {
    loading = true;
    try {
      const gl = await import('./maplibre-gl.mjs');
      if (!view || signal.aborted || !container.clientWidth) return;
      gl.setWorkerCount(1);
      const current = map = new gl.Map({
        container, style: streetStyle(night), ...camera(container, position, width),
        canvasContextAttributes: {powerPreference: 'low-power'},
        interactive: false, attributionControl: false, trackResize: false, fadeDuration: 0,
        transformRequest: tileRequest
      });
      const unavailable = () => {
        if (map === current) fallback();
      };
      current.on('error', unavailable);
      current.on('webglcontextlost', unavailable);
      current.on('idle', () => {
        if (map === current) display(current.queryRenderedFeatures().length > 0);
      });
    } catch {
      fallback();
    } finally {
      loading = false;
    }
  }

  function sync(resized) {
    if (!view || signal.aborted || !container.clientWidth) return;
    const scheme = document.documentElement.style.colorScheme;
    const dark = scheme === 'dark' || (scheme !== 'light' && system.matches);
    if (map) {
      if (night !== dark) {
        display(false);
        map.setStyle(streetStyle(dark));
      }
      if (resized) map.resize();
      map.jumpTo(camera(container, position, width));
    }
    night = dark;
    if (!map && !loading) start();
  }

  signal.addEventListener('abort', release, {once: true});
  return (target, center, meters, newFix) => {
    if (!target || Math.abs(center.latitude) > 85) {
      failed = false;
      return release();
    }
    if (newFix) failed = false;
    if (failed || signal.aborted) return;
    const moved = target !== view;
    if (moved || newFix) display(false);
    if (moved) {
      view = target;
      view.prepend(container);
      resize.observe(container);
    }
    position = center;
    width = meters;
    sync(moved);
  };
}
