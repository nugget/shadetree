import {dateExamples, wallTime} from './format.js';
import {preferenceChoice} from './personal.js';
import {$} from './shell.js';

// A day above twelve and an afternoon clock make both choices unambiguous.
const day = '2026-03-14';
const select = $('#date-time select');
for (const [value, label] of dateExamples(day)) select.add(new Option(label, value));

preferenceChoice('#date-time', 'Format saved.', () => {
  $('#date-time-preview').textContent = wallTime(day, day + 'T16:05:00');
});
