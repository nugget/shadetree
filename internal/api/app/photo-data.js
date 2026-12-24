import {parse} from './exifr.js';

// Keep the camera's wall clock. The phone's current zone may be different.
function capture(tags) {
  const parts = /^(\d{4}):(\d\d):(\d\d) (\d\d:\d\d:\d\d)$/.exec(tags.DateTimeOriginal);
  if (!parts) return;
  const day = parts.slice(1, 4).join('-');
  const clock = day + 'T' + parts[4];
  const time = new Date(clock + 'Z');
  if (!Number.isFinite(+time) || !time.toISOString().startsWith(clock)) return;
  const value = {filled_on: day};
  const offset = tags.OffsetTimeOriginal;
  if (/^[+-](?:(?:0\d|1[0-3]):[0-5]\d|14:00)$/.test(offset) && offset !== '-00:00') {
    const digits = /^\d{1,6}$/.test(tags.SubSecTimeOriginal) ? '.' + tags.SubSecTimeOriginal : '';
    value.filled_at = clock + digits + offset;
    value.time_zone = offset;
  }
  return value;
}

function locationData(tags) {
  const {latitude, longitude, GPSAltitude: altitude, GPSAltitudeRef, GPSHPositioningError: accuracy} = tags;
  if (!/^[NS]$/.test(tags.GPSLatitudeRef) || !/^[EW]$/.test(tags.GPSLongitudeRef) ||
      !Number.isFinite(latitude) || !Number.isFinite(longitude) || Math.abs(latitude) > 90 || Math.abs(longitude) > 180) return;
  const ref = GPSAltitudeRef?.[0] ?? GPSAltitudeRef;
  const value = {latitude: +latitude.toFixed(6), longitude: +longitude.toFixed(6), location_source: 'photo'};
  if (Number.isFinite(accuracy) && accuracy >= 0 && accuracy <= 999999.99) value.location_accuracy_m = +accuracy.toFixed(2);
  if ((ref === 0 || ref === 1) && Number.isFinite(altitude) && altitude >= 0 && altitude <= 999999.99) {
    value.elevation_m = +altitude.toFixed(2) * (ref ? -1 : 1);
  }
  return value;
}

export async function photoData(file) {
  const tags = await parse(file, {reviveValues: false, translateValues: false, xmp: false}) || {};
  const temperature = tags.AmbientTemperature;
  return {
    date: capture(tags), location: locationData(tags),
    temperature: Number.isFinite(temperature) && Math.abs(temperature) <= 999.99 ?
      {temperature_c: +temperature.toFixed(2)} : undefined
  };
}
