import {field} from './records.js';
import {duration, timestamp} from './format.js';
import {$, element, read, sectionLoader} from './shell.js';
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
  const list = $('#about');
  list.replaceChildren();
  field(list, 'Version', data.version, data.modified ? 'Built with uncommitted changes' : '');
  field(list, 'Commit', short(data.revision), data.branch ? 'Branch ' + data.branch : '');
  field(list, 'Built', timestamp(data.build_date));
  field(list, 'Running since', timestamp(data.started_at), 'Up ' + duration(data.uptime_seconds));
  field(list, 'Go', data.go_version, data.platform);
  const links = [
    link('Release notes', data.release_url), link('Commit', data.commit_url), link('Source code', data.source_url)
  ].filter(Boolean);
  $('#about-links').replaceChildren(...links);
  $('#about-links').hidden = !links.length;
  // The section index is hidden on phones, so fall back to the list itself.
  list.tabIndex = -1;
  return links[0] || list;
}

startWithPicker(() => sectionLoader($('#about-status'), 'the server', () => read('admin/about'), render)(), true);
