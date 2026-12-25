import {field} from './records.js';
import {duration, timestamp} from './format.js';
import {$, canReadAbout, element, Notice, read, sectionLoader} from './shell.js';
import {startWithPicker} from './vehicles.js';

// A short commit is enough to recognize a build. The full ID stays in the
// API response and the commit link.
const short = revision => revision?.slice(0, 12);

function link(text, href) {
  if (!href) return;
  const anchor = element('a', text, 'button');
  anchor.href = href;
  anchor.rel = 'noreferrer';
  return anchor;
}

function render({data}) {
  const release = $('#about-release');
  release.hidden = !data.release_url;
  const notes = $('#about-release a');
  if (!release.hidden) {
    notes.href = data.release_url;
    notes.textContent = 'Release notes for ' + data.release_tag;
    $('#about-release small').hidden = data.release_tag === data.version && !data.modified;
  }
  const list = $('#about');
  list.replaceChildren();
  field(list, 'Version', data.version, data.modified ? 'Built with uncommitted changes' : '');
  field(list, 'Commit', short(data.revision), data.branch ? 'Branch ' + data.branch : '');
  field(list, 'Built', timestamp(data.build_date));
  field(list, 'Running since', timestamp(data.started_at), 'Up ' + duration(data.uptime_seconds));
  field(list, 'Go', data.go_version, data.platform);
  const links = [link('Commit', data.commit_url), link('Source code', data.source_url)].filter(Boolean);
  $('#about-links').replaceChildren(...links);
  $('#about-links').hidden = !links.length;
  // A build without a source address has no links to focus after a retry.
  list.tabIndex = -1;
  return release.hidden ? links[0] || list : notes;
}

startWithPicker(user => {
  if (!canReadAbout(user.role)) throw new Notice('Only members and administrators can open About Shadetree.');
  return sectionLoader($('#about-status'), 'the server', () => read('about'), render)();
});
