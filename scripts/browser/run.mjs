// The test server selects exactly one workflow for this disposable profile.
const workflows = {
  guest: () => import('./guest.mjs'),
  preferences: () => import('./preferences.mjs'),
  capture: () => import('./capture.mjs'),
  dashboard: () => import('./dashboard.mjs'),
  services: () => import('./services.mjs'),
  vehicle: () => import('./vehicle.mjs'),
  wheels: () => import('./wheels.mjs'),
  journal: () => import('./journal.mjs'),
  measurements: () => import('./measurements.mjs'),
  timeline: () => import('./timeline.mjs'),
  fillups: () => import('./fillups.mjs'),
  media: () => import('./media.mjs'),
  administration: () => import('./administration.mjs')
};
const area = process.env.TEST_AREA;
if (!Object.hasOwn(workflows, area)) throw new Error('Unknown browser area');
await workflows[area]();
