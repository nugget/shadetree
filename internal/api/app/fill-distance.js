// Keep distances and editing independent of tile availability.
const meters = 111200;
const longitude = degrees => (degrees + 540) % 360 - 180;
const eastScale = center => meters * Math.cos(center.latitude * Math.PI / 180);

export function offset(center, point) {
  return [longitude(point.longitude - center.longitude) * eastScale(center),
    (center.latitude - point.latitude) * meters];
}

export function neighbors(recent, center) {
  if (center.latitude == null || center.location_accuracy_m > 100) return [];
  return recent.flatMap(fill => {
    if (fill.latitude == null || fill.location_accuracy_m > 100) return [];
    const distance = Math.hypot(...offset(center, fill));
    return distance <= 100 ? [{fill, distance: Math.round(distance)}] : [];
  });
}

export function movePoint(start, east, south) {
  return {
    latitude: Math.max(-89.9, Math.min(89.9, start.latitude - south / meters)),
    longitude: longitude(start.longitude + east / eastScale(start))
  };
}
