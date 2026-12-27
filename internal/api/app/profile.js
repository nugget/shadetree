import {pictureEditor} from './picture.js';
import {startPersonal} from './personal.js';
import {$} from './shell.js';

startPersonal(user => {
  pictureEditor($('#profile-picture'), user, {self: true});
});
