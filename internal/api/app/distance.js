// Suggest a unit only for a new value. A saved reading or draft owns its
// unit, even if the vehicle or account has since changed.
export function distanceUnit(vehicle, preferences, latest) {
  return vehicle.odometer_unit || preferences.distance_unit || latest?.unit || '';
}

// Setting a RadioNodeList's value to an empty string leaves the previous
// choice selected. Clear it explicitly when the next record has no default.
export function setDistanceUnit(radios, unit) {
  for (const radio of radios) radio.checked = radio.value === unit;
}
