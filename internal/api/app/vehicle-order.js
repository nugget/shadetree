export function sortVehicles(vehicles, preferences, history = []) {
  const order = preferences.vehicle_sort === 'custom' ? preferences.vehicle_order :
    preferences.vehicle_sort === 'recent' ? history : [];
  const rank = new Map(order.map((id, i) => [id, i]));
  return [...vehicles].sort((a, b) => (rank.get(a.id) ?? Infinity) - (rank.get(b.id) ?? Infinity) ||
    a.display_name.localeCompare(b.display_name));
}

// Only active vehicles can move. Keep every absent ID in its original slot,
// then append any remaining active vehicles, including newly ranked ones.
export function mergeOrder(saved, visible) {
  const active = new Set(visible);
  let index = 0;
  const merged = saved.map(id => active.has(id) ? visible[index++] : id);
  return merged.concat(visible.slice(index));
}
