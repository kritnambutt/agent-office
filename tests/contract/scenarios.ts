// What the contract tests do in the office, in order. Each scenario runs on a fresh office (two
// floors, alpha and beta, and a fake agent), and its recording is kept in fixtures/<name>.json.
// A step's name says what it does; keep them in plain words, since a failing step is named by it.
import type { Session } from './recorder.js';
import { parked } from '../../src/shared/garage.js';

export interface Scenario {
  name: string;
  run(s: Session): Promise<void>;
}

/** Where someone stands when they come in, and how they look, so arriving is the same every run. */
const at = (floor: string, x: number, z: number, look: number) => ({ floor, x, y: 0, z, rotY: 0, skin: look, hair: look, style: look % 4, color: '#3366cc' });

/** Stepping out of the elevator, people spread out at random a little, so where they stand is masked. */
const elevator = { mask: ['x', 'z'] };

// A worker starts with a title from its prompt before the fake agent names the task.
const taskNamed = (s: Session) => (s.last('ada', 'worker.update')?.worker as { task?: { name: string } } | undefined)?.task?.name === 'Greeter';

export const SCENARIOS: Scenario[] = [
  {
    name: 'sign-in',
    async run(s) {
      await s.step('health and the sign-in options, signed out', async () => {
        await s.http('ada', 'GET', '/api/health');
        await s.http('ada', 'GET', '/api/login');
        await s.http('ada', 'GET', '/api/claim');
      });
      await s.step('pages and the API refuse a browser that is signed out', async () => {
        await s.http('ada', 'GET', '/');
        await s.http('ada', 'GET', '/lite');
        await s.http('ada', 'GET', '/api/whoami');
      });
      await s.step('a wrong password, then the right one', async () => {
        await s.http('ada', 'POST', '/api/login', { password: 'nope' });
        await s.http('ada', 'POST', '/api/login', { password: 'contract-password' });
        await s.http('ada', 'GET', '/api/whoami');
      });
      await s.step('a bad body and a used-up sign-in link', async () => {
        await s.http('bob', 'POST', '/api/login', 'not an object');
        await s.http('bob', 'POST', '/api/link', { key: 'x'.repeat(32) });
        await s.http('bob', 'POST', '/api/join', { token: 'nope', peek: true });
      });
      await s.step('signing out', async () => {
        await s.http('ada', 'POST', '/api/logout');
        await s.http('ada', 'GET', '/api/whoami');
      });
    },
  },
  {
    name: 'presence',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in on alpha', () => s.enter('bob', at('alpha', 4, 2, 2)));
      await s.step('ada walks', () => s.send('ada', { t: 'move', x: 3, y: 0, z: 3, rotY: 1.5, moving: true }));
      await s.step('ada stops', () => s.send('ada', { t: 'move', x: 3.5, y: 0, z: 3, rotY: 1.5, moving: false }));
      await s.step('ada waves', () => s.send('ada', { t: 'emote', emote: 'wave' }));
      await s.step('bob says hello', () => s.send('bob', { t: 'chat', text: 'hello <b>ada</b> 👋' }));
      await s.step('ada changes her name and look', () => s.send('ada', { t: 'profile', name: 'Ada L', color: '#cc3366', look: { skin: 3, hair: 4, style: 1 } }));
      await s.step('bob says what he is doing', () => s.send('bob', { t: 'doing', what: 'reading the board', reading: true }));
      await s.step('bob turns his voice on', () => s.send('bob', { t: 'voice', voice: true, muted: false, sharing: false }));
      await s.step('a message the office does not know is ignored', () => s.send('ada', { t: 'no.such.message' }));
      await s.step('bob leaves', () => s.leave('bob'));
    },
  },
  {
    name: 'floors',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in on beta', () => s.enter('bob', at('beta', 2, 2, 2)));
      await s.step('ada rides the elevator to beta', () => s.send('ada', { t: 'floor.go', floor: 'beta' }), elevator);
      await s.step('ada goes back to alpha, arriving where she says', () => s.send('ada', { t: 'floor.go', floor: 'alpha', at: { x: 5, y: 0, z: 5, rotY: 0 } }));
      await s.step('a floor that is not there', () => s.send('ada', { t: 'floor.go', floor: 'gamma' }));
      await s.step('ada goes up to the roof', () => s.send('ada', { t: 'floor.go', floor: '@roof' }), elevator);
      await s.step('ada moves the workspace folder, then puts it back', async () => {
        await s.send('ada', { t: 'floor.projectsDir', dir: '~/work' });
        await s.send('ada', { t: 'floor.projectsDir', dir: '' });
      });
      await s.step('a workspace folder that is not a full path', () => s.send('ada', { t: 'floor.projectsDir', dir: 'work' }));
      await s.step('bob leaves', () => s.leave('bob'));
      await s.step('someone coming back to a floor that has gone lands on the first one', () => s.enter('carol', at('gamma', 1, 1, 3)), elevator);
    },
  },
  {
    name: 'desk-signs',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      // The building's outside shows how far each floor's back office goes.
      const building = { until: () => !!s.last('ada', 'floors') };
      await s.step('ada labels a desk', () => s.send('ada', { t: 'desk.label', deskId: 'desk-1', text: 'Front desk', color: '#ffcc00' }));
      await s.step('ada paints it green', () => s.send('ada', { t: 'desk.label', deskId: 'desk-1', text: '  Front   desk ', color: '#06d6a0' }));
      await s.step('a bean bag cannot have a sign', () => s.send('ada', { t: 'desk.label', deskId: 'beanbag-1', text: 'Nap' }));
      await s.step('ada takes the sign down', () => s.send('ada', { t: 'desk.label', deskId: 'desk-1', text: '' }));
      await s.step('taking down a sign that is not there', () => s.send('ada', { t: 'desk.label', deskId: 'desk-2', text: '' }));
      await s.step('ada knocks out the back wall', () => s.send('ada', { t: 'floor.expand' }), building);
      await s.step('and again', () => s.send('ada', { t: 'floor.expand' }), building);
      await s.step('it cannot go back any further', () => s.send('ada', { t: 'floor.expand' }));
      await s.step('ada walls the last row back up', () => s.send('ada', { t: 'floor.shrink' }), building);
      await s.step('and the first', () => s.send('ada', { t: 'floor.shrink' }), building);
      await s.step('there is no back office left', () => s.send('ada', { t: 'floor.shrink' }));
    },
  },
  {
    // ⚙️ Settings' worker limit: hiring past it is refused until it's taken off.
    name: 'worker-limit',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('a limit that is not one', () => s.send('ada', { t: 'machine.limit', limit: 0 }));
      await s.step('ada sets the worker limit to 1', () => s.send('ada', { t: 'machine.limit', limit: 1 }));
      const drop = (m: Record<string, unknown>) => m.t === 'screen';
      await s.step('ada hires a shell at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', kind: 'shell' }), { until: () => !!s.last('ada', 'worker.update'), drop });
      await s.step('another is over the limit', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-2', kind: 'shell' }), { until: () => !!s.last('ada', 'toast'), drop });
      await s.step('ada takes the limit off', () => s.send('ada', { t: 'machine.limit', limit: null }), { drop });
    },
  },
  {
    // The 3D office's toys on a floor: the basketball, the cars and the jukebox.
    name: 'toys',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in too', () => s.enter('bob', at('alpha', 2, 2, 2)));
      await s.step('ada picks up the ball', () => s.send('ada', { t: 'ball.take' }));
      await s.step('bob cannot take it from her', () => s.send('bob', { t: 'ball.take' }));
      await s.step('a throw far too hard is not one', () => s.send('ada', { t: 'ball.throw', x: 0, y: 1, z: 0, vx: 90, vy: 0, vz: 0 }));
      await s.step('ada throws it', () => s.send('ada', { t: 'ball.throw', x: 0, y: 1.5, z: 0, vx: 2, vy: 4, vz: 1 }));
      await s.step('bob picks it up and rides to beta, and alpha hears it is back by the hoop', () => s.send('bob', { t: 'ball.take' }));
      await s.step('bob takes the elevator', () => s.send('bob', { t: 'floor.go', floor: 'beta' }), elevator);
      const car = parked()[0];
      await s.step('ada gets in the first car', () => s.send('ada', { t: 'car.enter', car: 0, seat: 'driver' }));
      await s.step('a seat that is not one', () => s.send('ada', { t: 'car.enter', car: 1, seat: 'roof' }));
      await s.step('bob comes back and gets in beside her', () => s.send('bob', { t: 'floor.go', floor: 'alpha', at: { x: 3, y: 0, z: 3, rotY: 0 } }));
      await s.step('bob takes the passenger seat', () => s.send('bob', { t: 'car.enter', car: 0, seat: 'passenger' }));
      await s.step('bob cannot drive it', () => s.send('bob', { t: 'car.drive', car: 0, x: car.x, z: car.z, rotY: 0, speed: 3, steer: 0 }));
      await s.step('ada drives off flat out', () => s.send('ada', { t: 'car.drive', car: 0, x: car.x, z: car.z + 0.5, rotY: 7, speed: 99, steer: 2 }));
      await s.step('not off the pavement', () => s.send('ada', { t: 'car.drive', car: 0, x: 5000, z: 5000, rotY: 0, speed: 1, steer: 0 }));
      await s.step('ada honks', () => s.send('ada', { t: 'car.honk' }));
      await s.step('ada gets out', () => s.send('ada', { t: 'car.leave' }));
      await s.step('ada puts on a tune', () => s.send('ada', { t: 'jukebox.play', track: 'coffee-break' }));
      await s.step('a tune it does not have', () => s.send('ada', { t: 'jukebox.play', track: 'nope' }));
      await s.step('a link that is not one', () => s.send('ada', { t: 'jukebox.play', url: 'ftp://radio.example/a.mp3' }));
      await s.step('bob tunes it to a stream', () => s.send('bob', { t: 'jukebox.play', url: ' https://Radio.Example/live/late%20show.mp3 ' }));
      await s.step('ada skips to the next tune', () => s.send('ada', { t: 'jukebox.skip' }));
      await s.step('ada turns it off', () => s.send('ada', { t: 'jukebox.stop' }));
      await s.step('it is off already', () => s.send('ada', { t: 'jukebox.stop' }));
      await s.step('carol comes in and hears it is off', () => s.enter('carol', at('alpha', 4, 4, 3)));
    },
  },
  {
    // The building's map: sitting down on it, picking another, and the castle keeping a worker sent home.
    name: 'maps',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in too', () => s.enter('bob', at('alpha', 2, 2, 2)));
      await s.step('ada sits on the couch', () => s.send('ada', { t: 'sit', seat: 'couch:0' }));
      await s.step('bob cannot sit on her', () => s.send('bob', { t: 'sit', seat: 'couch:0' }));
      await s.step('bob takes the next place', () => s.send('bob', { t: 'sit', seat: 'couch:1' }));
      await s.step('a place the couch does not have', () => s.send('ada', { t: 'sit', seat: 'couch:9' }));
      await s.step('a roof stool is not on a floor', () => s.send('bob', { t: 'sit', seat: 'roof-stool-1:0' }));
      await s.step('a map that is not there', () => s.send('ada', { t: 'map.set', map: 'atlantis' }));
      await s.step('ada picks the castle, and everyone is off their seats', () => s.send('ada', { t: 'map.set', map: 'castle' }));
      await s.step('picking it again changes nothing', () => s.send('ada', { t: 'map.set', map: 'castle' }));
      await s.step('ada sits on the throne', () => s.send('ada', { t: 'sit', seat: 'throne:0' }));
      await s.step('the couch is not in the castle', () => s.send('bob', { t: 'sit', seat: 'couch:0' }));
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || m.t === 'term.data';
      await s.step('ada hires a shell at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', kind: 'shell' }), { until: () => !!s.last('ada', 'worker.update'), drop });
      const id = (s.last('ada', 'worker.update')?.worker as { id: string }).id;
      await s.step('ada sends it home, and the castle locks it up', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove'), mask: ['at'], drop });
      await s.step('carol comes in and finds it in the dungeon', () => s.enter('carol', at('alpha', 4, 4, 3)), { mask: ['at'] });
      await s.step('ada puts the office back', () => s.send('ada', { t: 'map.set', map: 'office' }));
    },
  },
  {
    // Pictures on a floor's walls, and the office fetching one for the 3D view.
    name: 'decor',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      const pic = { url: ' https://Pics.Example/cat.png ', wall: 'north', u: 30, y: 9, w: 2, h: 1, title: '  Our\tcat ', frame: 2 };
      const id = { mask: ['id', 'at'] };
      await s.step('a picture with no link', () => s.send('ada', { t: 'decor.add', decor: { ...pic, url: '' } }));
      await s.step('a picture on no wall', () => s.send('ada', { t: 'decor.add', decor: { ...pic, wall: 'ceiling' } }));
      await s.step('a picture with no size', () => s.send('ada', { t: 'decor.add', decor: { ...pic, w: 0 } }));
      await s.step('ada hangs a picture past the end of the wall, and it slides back on', () => s.send('ada', { t: 'decor.add', decor: pic }), id);
      const hung = (s.last('ada', 'decor')?.items as { id: string }[])[0].id;
      await s.step('ada moves it to the west wall', () => s.send('ada', { t: 'decor.update', id: hung, decor: { wall: 'west', u: 0, y: 2 } }), id);
      await s.step('a picture taken down already', () => s.send('ada', { t: 'decor.update', id: 'gone', decor: { u: 1 } }));
      await s.step('bob comes in and sees it', () => s.enter('bob', at('alpha', 2, 2, 2)), id);
      await s.step('bob takes it down', () => s.send('bob', { t: 'decor.remove', id: hung }), id);
      await s.step('the office will not fetch a link that is not one', () => s.http('ada', 'GET', '/api/image?url=ftp%3A%2F%2Fx%2Fy.png'));
      await s.step('or nothing at all', () => s.http('ada', 'GET', '/api/image'));
    },
  },
  {
    // A floor's whiteboard: who has it open, drawing on it (merged by version), and a picture on it.
    name: 'whiteboard',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in too', () => s.enter('bob', at('alpha', 2, 2, 2)));
      await s.step('ada opens the whiteboard', () => s.send('ada', { t: 'wb.open' }));
      await s.step('bob opens it too', () => s.send('bob', { t: 'wb.open' }));
      const rect = { id: 'r1', type: 'rectangle', version: 2, versionNonce: 50, index: 'a1', x: 10, y: 20, width: 30.5, height: 40, strokeColor: '#1e1e1e', groupIds: [], boundElements: null, isDeleted: false, updated: 1 };
      await s.step('ada draws a rectangle, and things that are not elements', () =>
        s.send('ada', { t: 'wb.update', elements: [rect, { id: 'bad id!', type: 'x', version: 1, versionNonce: 1 }, { id: 's', type: 'selection', version: 1, versionNonce: 1 }, { id: 'v0', type: 'line', version: 0, versionNonce: 1 }] }),
      );
      await s.step('an older copy changes nothing', () => s.send('bob', { t: 'wb.update', elements: [{ ...rect, version: 1, x: 99 }] }));
      await s.step('bob moves it, and the tie goes to the lower nonce', () => s.send('bob', { t: 'wb.update', elements: [{ ...rect, versionNonce: 10, x: 15 }, { id: 't1', type: 'text', version: 1, versionNonce: 3, text: 'hello', index: 'a0' }] }));
      await s.step('ada points with the laser', () => s.send('ada', { t: 'wb.pointer', x: 5, y: 6, tool: 'laser', button: 'down', selected: ['r1', 'x'.repeat(150)] }));
      const png = { id: 'f1', mimeType: 'image/png', dataURL: 'data:image/png;base64,iVBORw0KGgo=', created: 5 };
      await s.step('a picture that is not one', () => s.http('ada', 'POST', '/api/whiteboard/file?floor=alpha', { ...png, mimeType: 'text/plain', dataURL: 'data:text/plain,hi' }));
      await s.step('ada puts a picture on it', () => s.http('ada', 'POST', '/api/whiteboard/file?floor=alpha', png));
      await s.step('bob fetches the picture', () => s.http('bob', 'GET', '/api/whiteboard/file?floor=alpha&id=f1'));
      await s.step('a picture that is not there', () => s.http('bob', 'GET', '/api/whiteboard/file?floor=alpha&id=f2'));
      await s.step('carol comes in and finds the drawing', () => s.enter('carol', at('alpha', 4, 4, 3)));
      await s.step('bob rides to beta, and alpha hears he has put it down', () => s.send('bob', { t: 'floor.go', floor: 'beta' }), elevator);
      await s.step('ada closes it', () => s.send('ada', { t: 'wb.close' }));
    },
  },
  {
    // The agents standing by the boards: asking one hires it there, and asking again types into its session.
    name: 'stations',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; deskId?: string; status?: string; activity?: string };
      const agent = () => s.all('ada', 'worker.update').map((m) => m.worker as W).findLast((w) => w.deskId === 'station-queue');
      const ready = () => !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      const drop = (m: Record<string, unknown>) => m.t === 'screen';
      await s.step('there is no agent at a desk', () => s.send('ada', { t: 'station.prompt', deskId: 'desk-1', prompt: 'hello' }));
      await s.step('an empty request', () => s.send('ada', { t: 'station.prompt', deskId: 'station-queue', prompt: '  ' }));
      await s.step('ada asks the queue agent, which hires it', () => s.send('ada', { t: 'station.prompt', deskId: 'station-queue', prompt: 'Queue a fix for the docs' }), {
        until: () => ready() && agent()?.status === 'starting',
        drop,
      });
      const id = agent()!.id;
      await s.step('ada asks it something else, typed into its session', () => s.send('ada', { t: 'station.prompt', deskId: 'station-queue', prompt: 'And the tests' }), {
        until: () => agent()?.activity === 'And the tests',
        drop,
      });
      await s.step('ada sends it home', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove'), drop });
    },
  },
  {
    // The dog: what everyone on its floor hears when someone names it, or makes it another breed or coat.
    name: 'dog',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in too', () => s.enter('bob', at('alpha', 2, 2, 2)));
      await s.step('ada names the dog', () => s.send('ada', { t: 'dog.name', name: '  Rex\u0007 the Great Dog of the Office  ' }));
      await s.step('ada makes it a pug', () => s.send('ada', { t: 'dog.breed', breed: 'pug' }));
      await s.step('a breed there is not', () => s.send('ada', { t: 'dog.breed', breed: 'wolf' }));
      await s.step('bob gives it a white coat', () => s.send('bob', { t: 'dog.coat', coat: 6 }));
      await s.step('a coat there is not', () => s.send('bob', { t: 'dog.coat', coat: 7 }));
      await s.step('bob pats it', () => s.send('bob', { t: 'dog.pet' }));
      await s.step('ada gives it back its own name', () => s.send('ada', { t: 'dog.name', name: '' }));
    },
  },
  {
    // The arcade cabinet: one player at a time, the office following the game, and the high scores.
    name: 'cabinet',
    async run(s) {
      const cells = '0'.repeat(200);
      const frame = (score: number, pieces: number, state = 'play') => ({ cells, next: 2, hold: 0, score, lines: 0, level: 1, pieces, state });
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('bob comes in too', () => s.enter('bob', at('alpha', 2, 2, 2)));
      await s.step('ada steps up to the cabinet', () => s.send('ada', { t: 'cabinet.play' }));
      await s.step('bob cannot play on her game', () => s.send('bob', { t: 'cabinet.play' }));
      await s.step('ada lands a piece, and bob watches', () => s.send('ada', { t: 'cabinet.frame', frame: frame(30, 1) }));
      await s.step('a frame that is not one', () => s.send('ada', { t: 'cabinet.frame', frame: { ...frame(40, 2), cells: 'x' } }));
      await s.step('bob cannot send frames for her', () => s.send('bob', { t: 'cabinet.frame', frame: frame(900, 2) }));
      await s.step('carol comes in and sees the game on its screen', () => s.enter('carol', at('alpha', 4, 4, 3)));
      await s.step('the game is over, and goes on the table', () => s.send('ada', { t: 'cabinet.frame', frame: frame(60, 2, 'over') }), {
        until: () => !!s.last('ada', 'toast'),
      });
      await s.step('ada starts another', () => s.send('ada', { t: 'cabinet.play', game: 'nosuchgame' }));
      await s.step('a score no game could make', () => s.send('ada', { t: 'cabinet.frame', frame: frame(5000, 3) }));
      await s.step('ada steps away', () => s.send('ada', { t: 'cabinet.leave' }));
      await s.step('bob has a go and takes the elevator mid-game', () => s.send('bob', { t: 'cabinet.play' }));
      await s.step('bob rides to beta', () => s.send('bob', { t: 'floor.go', floor: 'beta' }), elevator);
    },
  },
  {
    // The bookshelf: a floor's Markdown files, one to read, and a picture one shows.
    name: 'docs',
    async run(s) {
      await s.step('ada comes in on beta', () => s.enter('ada', at('beta', 2, 2, 1)));
      const mtime = { mask: ['mtime'] };
      await s.step('ada looks at the bookshelf', () => s.http('ada', 'GET', '/api/docs?floor=beta'), mtime);
      await s.step('alpha has none', () => s.http('ada', 'GET', '/api/docs?floor=alpha'));
      await s.step('ada reads the guide', () => s.http('ada', 'GET', '/api/docs/file?floor=beta&path=docs%2Fguide.md'));
      await s.step('only Markdown', () => s.http('ada', 'GET', '/api/docs/file?floor=beta&path=docs%2Fdot.png'));
      await s.step('nothing outside the project', () => s.http('ada', 'GET', '/api/docs/file?floor=beta&path=..%2Falpha%2FREADME.md'));
      await s.step('a doc that is not there', () => s.http('ada', 'GET', '/api/docs/file?floor=beta&path=gone.md'));
      await s.step('no path', () => s.http('ada', 'GET', '/api/docs/file?floor=beta'));
      await s.step('the picture in a doc', () => s.http('ada', 'GET', '/api/docs/picture?floor=beta&path=docs%2Fdot.png'));
      await s.step('only pictures', () => s.http('ada', 'GET', '/api/docs/picture?floor=beta&path=README.md'));
      await s.step('a floor that is not there', () => s.http('ada', 'GET', '/api/docs?floor=nope'));
    },
  },
  {
    // ⚙️ Settings' team notifications: pointing the office at a webhook, and off again.
    name: 'notify',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('something that is not a link', () => s.send('ada', { t: 'notify.webhook', url: 'not a link' }));
      await s.step('a link that is not http', () => s.send('ada', { t: 'notify.webhook', url: 'ftp://example.com/hook' }));
      await s.step('ada sets up a Slack webhook', () => s.send('ada', { t: 'notify.webhook', url: ' https://hooks.slack.com/services/T0/B0/abcdefgh ' }));
      await s.step('bob comes in and sees where it goes, never the link', () => s.enter('bob', at('alpha', 2, 2, 2)));
      await s.step('ada turns it off', () => s.send('ada', { t: 'notify.webhook', url: '' }));
      await s.step('a test with none set', () => s.send('ada', { t: 'notify.test' }), { until: () => !!s.last('ada', 'toast') });
    },
  },
  {
    // The building overview: what each worker has been through (its tool calls, turns, hooks and
    // subagents). Its stretches of work hang on how long each took, so they're left to the unit tests.
    name: 'overview',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('ada opens the overview of an empty building', () => s.send('ada', { t: 'overview.watch', on: true }));
      await s.step('and closes it', () => s.send('ada', { t: 'overview.watch', on: false }));
      type W = { id: string; status?: string; activity?: string };
      const worker = () => s.last('ada', 'worker.update')?.worker as W | undefined;
      const is = (status: string, activity?: string) => () => worker()?.status === status && (activity === undefined || worker()?.activity === activity);
      const ready = () => !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || m.t === 'worker.update' || m.t === 'term.data' || m.t === 'floors';
      await s.step('ada hires a worker at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'claude' }), { until: () => ready() && worker()?.status === 'starting', drop });
      const id = worker()!.id;
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: id }), { until: () => !!s.last('ada', 'term.snapshot'), drop: (m) => drop(m) || m.t === 'term.snapshot' });
      const hook = (event: string, payload: unknown) => () => s.send('ada', { t: 'term.input', workerId: id, data: `hook ${event} ${JSON.stringify(payload)}\r` });
      await s.step('its session starts', hook('SessionStart', { session_id: 's1', source: 'startup' }), { until: is('idle'), drop });
      await s.step('it takes a prompt', hook('UserPromptSubmit', { session_id: 's1', prompt: 'Read it' }), { until: is('working', 'Read it'), drop });
      await s.step('it reads a file', hook('PreToolUse', { session_id: 's1', tool_name: 'Read', tool_input: { file_path: '/a.ts' } }), { until: is('working', 'Read: /a.ts'), drop });
      await s.step('and runs make', hook('PreToolUse', { session_id: 's1', tool_name: 'Bash', tool_input: { command: 'make' } }), { until: is('working', 'Bash: make'), drop });
      await s.step('its turn ends', hook('Stop', { session_id: 's1' }), { until: is('done'), drop });
      await s.step('ada opens the overview', () => s.send('ada', { t: 'overview.watch', on: true }), { mask: ['steps'], until: () => !!s.last('ada', 'overview') });
      await s.step('ada sends it home, and the overview hears', () => s.send('ada', { t: 'worker.kill', workerId: id }), {
        mask: ['steps'],
        until: () => !!s.last('ada', 'overview', (m) => JSON.stringify(m).includes('"workers":[]') && !JSON.stringify(m).includes(id)),
        drop,
      });
    },
  },
  {
    // The 🔎 search across chat and a floor's terminals, and a file dropped into a terminal.
    name: 'search-drop',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('ada says something', () => s.send('ada', { t: 'chat', text: 'the Build   is green' }));
      await s.step('a search too short to look for', () => s.http('ada', 'GET', '/api/search?q=b'));
      await s.step('a search of the chat', () => s.http('ada', 'GET', '/api/search?q=build%20IS'));
      type W = { id: string; status?: string };
      const worker = () => s.last('ada', 'worker.update')?.worker as W | undefined;
      const ready = () => !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || m.t === 'worker.update' || m.t === 'floors';
      await s.step('ada hires a worker at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'claude' }), { until: () => ready() && worker()?.status === 'starting', drop });
      const id = worker()!.id;
      await s.step('a search of its terminal', () => s.http('ada', 'GET', '/api/search?q=agent%20ready&floor=alpha'));
      await s.step('a search of a floor there is none of', () => s.http('ada', 'GET', '/api/search?q=agent%20ready&floor=nowhere'));
      await s.step('ada drops a file into its terminal', () => s.http('ada', 'POST', `/api/term/drop?floor=alpha&worker=${id}&name=my%20notes.txt`, { a: 1 }), { mask: ['path'] });
      await s.step('and into a worker there is none of', () => s.http('ada', 'POST', '/api/term/drop?floor=alpha&worker=nobody&name=x.txt', { a: 1 }));
      await s.step('a drop is only ever posted', () => s.http('ada', 'GET', '/api/term/drop?floor=alpha&worker=nobody'));
      await s.step('ada sends it home', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove'), drop });
    },
  },
  {
    // The meeting room: meetings it won't call, one it does (its workers sit down in its worktree),
    // stopping it, and clearing the table. The rounds themselves are left to the unit tests.
    name: 'meeting',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('a meeting of a kind there is none of', () => s.send('ada', { t: 'meeting.start', pattern: 'party', prompt: 'x', roles: [] }));
      await s.step('a meeting about nothing', () => s.send('ada', { t: 'meeting.start', pattern: 'debate', prompt: '  ', roles: [] }));
      await s.step('a review panel with no pull request', () => s.send('ada', { t: 'meeting.start', pattern: 'review', prompt: 'Review it', roles: [] }));
      await s.step('a red / blue meeting of three', () => s.send('ada', { t: 'meeting.start', pattern: 'redblue', prompt: 'Attack it', roles: ['a', 'b', 'c'] }));
      await s.step('map-reduce with too few parts', () => s.send('ada', { t: 'meeting.start', pattern: 'mapreduce', prompt: 'Map it', roles: [], parts: ['one'] }));
      await s.step('an output outside the project', () => s.send('ada', { t: 'meeting.start', pattern: 'debate', prompt: 'Pick', output: '../x.md', roles: [] }));
      await s.step('an unknown provider', () => s.send('ada', { t: 'meeting.start', pattern: 'debate', prompt: 'Pick', roles: [], provider: 'nobody' }));
      const meeting = () => (s.last('ada', 'meeting')?.state as { current?: { status: string; seats: { workerId?: string }[] } | null } | undefined)?.current;
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || m.t === 'worker.update' || m.t === 'floors' || m.t === 'term.data';
      const mask = ['worktree', 'notes', 'path', 'branch', 'text'];
      await s.step('ada calls a debate of two', () => s.send('ada', { t: 'meeting.start', pattern: 'debate', prompt: 'Pick a cache\nRedis or memory?', roles: ['Chair', 'chair'], rounds: 9, provider: 'claude' }), {
        until: () => meeting()?.seats.every((x) => x.workerId) === true,
        drop,
        mask,
      });
      await s.step('a second meeting while one is on', () => s.send('ada', { t: 'meeting.start', pattern: 'debate', prompt: 'Again', roles: [] }), { drop });
      await s.step('clearing the room while it is on', () => s.send('ada', { t: 'meeting.clear' }), { drop });
      await s.step('ada stops it', () => s.send('ada', { t: 'meeting.stop' }), { until: () => meeting()?.status === 'stopped', drop, mask });
      await s.step('and stops it again', () => s.send('ada', { t: 'meeting.stop' }), { drop });
      await s.step('ada clears the table', () => s.send('ada', { t: 'meeting.clear' }), { until: () => s.all('ada', 'worker.remove').length === 2 && meeting() === null, drop, mask });
      await s.step('and clears it again', () => s.send('ada', { t: 'meeting.clear' }), { drop });
    },
  },
  {
    // ⚙️ Settings' holiday theme and the sky's clock.
    name: 'sky-theme',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('ada dresses the office up for Halloween', () => s.send('ada', { t: 'theme.set', pick: 'halloween' }));
      await s.step('picking it again does nothing', () => s.send('ada', { t: 'theme.set', pick: 'halloween' }));
      await s.step('a theme there is none of', () => s.send('ada', { t: 'theme.set', pick: 'easter' }));
      await s.step('ada takes the decorations down', () => s.send('ada', { t: 'theme.set', pick: 'off' }));
      await s.step('ada puts the sky on the real time of day', () => s.send('ada', { t: 'sky.clock', real: true }));
      await s.step('and again', () => s.send('ada', { t: 'sky.clock', real: true }));
      await s.step('ada sets it to a day every hour', () => s.send('ada', { t: 'sky.clock', real: false }));
      await s.step('bob comes in and sees the sky and the theme as they are', () => s.enter('bob', at('alpha', 2, 2, 2)));
    },
  },
  {
    // Adding a checkout already on the machine as a floor, looking through its folders, and taking it off.
    name: 'building',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('ada looks through the projects folder', () => s.send('ada', { t: 'floor.browse', dir: '~/projects' }), { until: () => !!s.last('ada', 'floor.folders') });
      await s.step('a folder that is not there', () => s.send('ada', { t: 'floor.browse', dir: '~/nope' }), { until: () => !!s.last('ada', 'floor.folders') });
      // Any folder is a project, git or not (a folder without git is unit-tested in addfloor_test.go), but not one inside a checkout, nor the home folder.
      await s.step('a folder inside a checkout', () => s.send('ada', { t: 'floor.add', repo: '~/projects/beta/docs' }), { until: () => !!s.last('ada', 'floor.added') });
      await s.step('the home folder', () => s.send('ada', { t: 'floor.add', repo: '~' }), { until: () => !!s.last('ada', 'floor.added') });
      await s.step('something that is not a repository', () => s.send('ada', { t: 'floor.add', repo: 'not a repo' }), { until: () => !!s.last('ada', 'floor.added') });
      await s.step('ada adds the gamma checkout as a floor', () => s.send('ada', { t: 'floor.add', repo: '~/code/gamma' }), {
        until: () => !!s.last('ada', 'floor.added') && !!s.last('ada', 'floors', (m) => (m.floors as unknown[]).length === 3),
      });
      await s.step('adding it again', () => s.send('ada', { t: 'floor.add', repo: '~/code/gamma/' }), { until: () => !!s.last('ada', 'floor.added') });
      await s.step('ada rides the elevator to gamma', () => s.send('ada', { t: 'floor.go', floor: 'gamma' }), { ...elevator, until: () => !!s.last('ada', 'floors') });
      await s.step('stopping a clone that is not there', () => s.send('ada', { t: 'floor.cancel', floor: 'gamma' }));
      await s.step('ada takes gamma off the building', () => s.send('ada', { t: 'floor.remove', floor: 'gamma' }), {
        ...elevator,
        until: () => !!s.last('ada', 'floor.enter') && !!s.last('ada', 'floors', (m) => (m.floors as unknown[]).length === 2),
      });
      await s.step('a floor that is not there', () => s.send('ada', { t: 'floor.remove', floor: 'gamma' }));
    },
  },
  {
    name: 'workers',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; task?: { name: string } };
      const newest = () => s.last('ada', 'worker.update')?.worker as W | undefined;
      // Hired, its agent has said it's ready, and the office has named its task.
      const ready = () => newest()?.task?.name === 'Greeter' && !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      await s.step('ada hires a worker at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', prompt: 'Say hello', provider: 'claude' }), { until: ready });
      const worker = newest();
      if (!worker) throw new Error('no worker.update after worker.spawn');
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: worker.id }), { until: () => !!s.last('ada', 'term.snapshot') });
      const echoed = () => (s.last('ada', 'term.data') ? s.all('ada', 'term.data').map((m) => m.data).join('').includes('hi') : false);
      await s.step('ada types into it', () => s.send('ada', { t: 'term.input', workerId: worker.id, data: 'hi\r' }), { until: echoed });
      await s.step('ada closes the terminal', () => s.send('ada', { t: 'worker.detach', workerId: worker.id }));
      await s.step('ada sends the worker home', () => s.send('ada', { t: 'worker.kill', workerId: worker.id }), { until: () => !!s.last('ada', 'worker.remove') });
    },
  },
  {
    name: 'providers',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('a model its provider does not take is turned down', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'codex', model: 'gpt 5' }));
      await s.step('so is an effort for a provider that takes none', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'cursor', effort: 'high' }));
      type W = { id: string; provider?: string };
      const hired = (provider: string) => s.all('ada', 'worker.update').map((m) => m.worker as W).find((w) => w.provider === provider);
      // Hired, and its agent has said it's ready.
      const ready = (provider: string) => () => {
        const w = hired(provider);
        return !!w && !!s.last('ada', 'screen', (m) => m.workerId === w.id && JSON.stringify(m.lines).includes('fake agent ready'));
      };
      await s.step('ada hires a Codex worker with its own model and effort', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', prompt: 'Say hello', provider: 'codex', model: 'gpt-5.5', effort: 'high' }), { until: ready('codex') });
      const codex = hired('codex')!.id;
      await s.step('ada hires a Gemini worker with its own model', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-2', provider: 'gemini', model: 'gemini-3-pro' }), { until: ready('gemini') });
      const gemini = hired('gemini')!.id;
      await s.step('the hire dialog asks for the models Codex lists', () => s.http('ada', 'GET', '/api/agents/codex/models'));
      await s.step('and for a provider whose CLI lists none', () => s.http('ada', 'GET', '/api/agents/antigravity/models'));
      const gone = () => s.all('ada', 'worker.remove').length === 2;
      await s.step('ada sends them home', () => {
        s.send('ada', { t: 'worker.kill', workerId: codex });
        s.send('ada', { t: 'worker.kill', workerId: gemini });
      }, { until: gone });
    },
  },
  {
    // An agent's hooks report on the office's loopback hook server, and its card follows its turn.
    name: 'hooks',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; status?: string; activity?: string; action?: string };
      const worker = () => s.last('ada', 'worker.update')?.worker as W | undefined;
      const is = (status: string, activity?: string) => () => worker()?.status === status && (activity === undefined || worker()?.activity === activity);
      const ready = () => !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      // Claude Code says itself when it's up (SessionStart): until then it's starting.
      await s.step('ada hires a worker at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'claude' }), { until: () => ready() && worker()?.status === 'starting' });
      const id = worker()!.id;
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: id }), { until: () => !!s.last('ada', 'term.snapshot') });
      const hook = (event: string, payload: unknown) => () => s.send('ada', { t: 'term.input', workerId: id, data: `hook ${event} ${JSON.stringify(payload)}\r` });
      await s.step('its session starts', hook('SessionStart', { session_id: 's1', source: 'startup' }), { until: is('idle') });
      // The fake agent names the task a moment after the prompt (the namer waits 800ms, longer than a
      // step's quiet spell), so the step waits for that name: else it lands in this step or the next by chance.
      await s.step('it takes a prompt', hook('UserPromptSubmit', { session_id: 's1', prompt: 'Read it' }), { until: () => is('working', 'Read it')() && taskNamed(s) });
      await s.step('it reads a file', hook('PreToolUse', { session_id: 's1', tool_name: 'Read', tool_input: { file_path: '/a.ts' } }), { until: is('working', 'Read: /a.ts') });
      await s.step('it asks for permission', hook('PermissionRequest', { session_id: 's1', tool_name: 'Bash', tool_input: { command: 'make' } }), { until: is('needs_input') });
      await s.step('it gets it', hook('PostToolUse', { session_id: 's1', tool_name: 'Bash', tool_input: { command: 'make' } }), { until: is('working') });
      await s.step('its turn ends', hook('Stop', { session_id: 's1' }), { until: is('done') });
      await s.step('ada sends it home', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove') });
    },
  },
  {
    // A worker manages the floor's other workers with office-workers, which the office puts on its PATH.
    name: 'office-workers',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; name: string; deskId?: string; status?: string; activity?: string };
      const at2 = (desk: string) => () => s.all('ada', 'worker.update').map((m) => m.worker as W).findLast((w) => w.deskId === desk);
      const ready = () => !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      await s.step('ada hires a worker at desk 1', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'claude' }), { until: () => ready() && at2('desk-1')()?.status === 'starting' });
      const id = at2('desk-1')()!.id;
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: id }), { until: () => !!s.last('ada', 'term.snapshot') });
      const ow = (args: string) => () => s.send('ada', { t: 'term.input', workerId: id, data: `ow ${args}\r` });
      const toasted = (text: string) => () => !!s.last('ada', 'toast', (m) => String(m.text).includes(text));
      // Screens come when the office's timers say (a keyframe now and then): its terminal's output
      // (term.data) says what the worker typed, and the other's worker.update what it was told.
      const drop = (m: Record<string, unknown>) => m.t === 'screen';
      await s.step('it hires another at desk 2', ow("hire --no-worktree --desk desk-2 --prompt 'Say hi'"), { until: () => toasted('with a task')() && !!at2('desk-2')(), drop });
      // By name: an id would differ from run to run.
      const { id: other, name } = at2('desk-2')()!;
      // Typed in as a paste, then Enter a moment later: the step waits for that Enter on its screen.
      const entered = () => !!s.last('ada', 'screen', (m) => m.workerId === other && (m.cursor as number[])?.[1] === 2);
      await s.step('it tells that one something', ow(`tell ${name} --prompt 'go on'`), { until: () => at2('desk-2')()?.activity === 'go on' && entered(), drop });
      await s.step('it sends that one home', ow(`home ${name}`), { until: () => !!s.last('ada', 'worker.remove', (m) => m.workerId === other), drop });
      await s.step('it says it has no pull request', ow('pr --none'), { until: toasted('has no pull request'), drop });
      await s.step('ada sends it home', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove', (m) => m.workerId === id) });
    },
  },
  {
    // A worker in a git worktree of its own: what it holds, and it goes with the worker when that's nothing.
    name: 'worktrees',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; status?: string; worktree?: { branch: string } };
      const newest = () => s.last('ada', 'worker.update')?.worker as W | undefined;
      const ready = () => !!newest()?.worktree && !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      // Screens come when the office's timers say: the worker's updates say what happened.
      const drop = (m: Record<string, unknown>) => m.t === 'screen';
      await s.step('ada hires a worker at desk 1 in a worktree of its own', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'claude', worktree: true }), { until: ready, drop });
      const id = newest()!.id;
      await s.step('ada asks what its worktree holds', () => s.send('ada', { t: 'worker.worktree', workerId: id }), { until: () => !!s.last('ada', 'worker.worktree'), drop });
      const told = () => !!s.last('ada', 'toast', (m) => /^(Deleted|Kept) /.test(String(m.text)));
      await s.step('ada sends it home, and its worktree and branch go too', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove') && told(), drop });
    },
  },
  {
    // The Changes window at a desk: what a worker changed, its diff, committing it, and a pull request with nowhere to push.
    name: 'changes',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; worktree?: { branch: string } };
      type C = { files: { path: string }[]; ahead: number; busy?: string };
      const newest = () => s.last('ada', 'worker.update')?.worker as W | undefined;
      const ready = () => !!newest()?.worktree && !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      // Screens come when the office's timers say, and so may a second "in progress" while a commit runs.
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || (m.t === 'changes' && !!(m.state as C).busy);
      await s.step('ada hires a worker at desk 1 in a worktree of its own', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', provider: 'claude', worktree: true }), { until: ready, drop });
      const id = newest()!.id;
      const state = (want: (c: C) => boolean) => () => !!s.last('ada', 'changes', (m) => !(m.state as C).busy && want(m.state as C));
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: id }), { until: () => !!s.last('ada', 'term.snapshot'), drop });
      await s.step('ada opens its Changes window', () => s.send('ada', { t: 'changes.watch', workerId: id }), { until: state((c) => c.files.length === 0), drop });
      await s.step('its worker writes a file', () => s.send('ada', { t: 'term.input', workerId: id, data: "sh printf 'one\\ntwo\\n' > notes.txt\r" }), { until: state((c) => c.files.length === 1), drop });
      await s.step('ada looks at its diff', () => s.send('ada', { t: 'changes.diff', workerId: id, path: 'notes.txt' }), { until: () => !!s.last('ada', 'changes.diff'), drop });
      await s.step('ada commits it with no message', () => s.send('ada', { t: 'changes.commit', workerId: id, message: ' ' }), { until: () => !!s.last('ada', 'toast'), drop });
      await s.step('ada commits it', () => s.send('ada', { t: 'changes.commit', workerId: id, message: 'Add notes' }), { until: () => !!s.last('ada', 'toast') && state((c) => c.ahead === 1)(), drop });
      await s.step('ada asks for a pull request', () => s.send('ada', { t: 'changes.pr', workerId: id, title: 'Add notes', body: '' }), { until: () => !!s.last('ada', 'toast') && !!s.last('ada', 'changes'), drop });
      await s.step('ada closes the window', () => s.send('ada', { t: 'changes.unwatch', workerId: id }), { drop });
      const told = () => !!s.last('ada', 'toast', (m) => /^(Deleted|Kept) /.test(String(m.text)));
      await s.step('ada sends it home', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove') && told(), drop });
    },
  },
  {
    // The 📋 task queue seats a worker per task, in a worktree of its own, and the task finishes with its turn.
    name: 'queue',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type T = { id: string; title: string; status: string; workerId?: string };
      // What a step's messages say: what the queue holds is kept from one step to the next.
      let tasks: T[] = [];
      const seen = () => {
        const q = s.last('ada', 'queue')?.state as { tasks: T[] } | undefined;
        if (q) tasks = q.tasks;
        return tasks;
      };
      const task = (title: string) => seen().find((t) => t.title === title);
      await s.step('ada pauses the queue', () => s.send('ada', { t: 'queue.limit', maxWorkers: 0 }), { until: () => !!s.last('ada', 'queue') });
      await s.step('ada queues two tasks', () => {
        s.send('ada', { t: 'queue.add', prompt: 'First task\nwith more to it', provider: 'claude' });
        s.send('ada', { t: 'queue.add', prompt: 'Second task', title: 'The second one', provider: 'claude' });
      }, { until: () => seen().length === 2 });
      const first = task('First task')!.id;
      const second = task('The second one')!.id;
      await s.step('ada moves the second one up', () => s.send('ada', { t: 'queue.move', taskId: second, delta: -1 }), { until: () => !!s.last('ada', 'queue') && seen()[0]?.id === second });
      await s.step('ada takes the first one off', () => s.send('ada', { t: 'queue.remove', taskId: first }), { until: () => !!s.last('ada', 'queue') && seen().length === 1 });
      await s.step('ada asks for an empty task', () => s.send('ada', { t: 'queue.add', prompt: '  ' }), { until: () => !!s.last('ada', 'toast', (m) => m.text === 'Empty task') });
      // Screens come when the office's timers say: the worker's updates and the queue say what happened.
      // A finished task has the office look for its pull request on GitHub, which isn't there in a run.
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || String(m.t).startsWith('gh.');
      const ready = () => !!s.last('ada', 'screen', (m) => JSON.stringify(m.lines).includes('fake agent ready'));
      await s.step('ada lets one worker at a time take tasks, and one sits down for it', () => s.send('ada', { t: 'queue.limit', maxWorkers: 1 }), {
        until: () => task('The second one')?.status === 'running' && ready() && taskNamed(s),
        drop,
      });
      const id = task('The second one')!.workerId!;
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: id }), { until: () => !!s.last('ada', 'term.snapshot'), drop });
      const hook = (event: string, payload: unknown) => () => s.send('ada', { t: 'term.input', workerId: id, data: `hook ${event} ${JSON.stringify(payload)}\r` });
      const status = (want: string) => () => (s.last('ada', 'worker.update', (m) => (m.worker as { id: string }).id === id)?.worker as { status?: string } | undefined)?.status === want;
      await s.step('its session starts', hook('SessionStart', { session_id: 's1', source: 'startup' }), { until: status('idle'), drop });
      await s.step('its turn ends, and so does the task', hook('Stop', { session_id: 's1' }), { until: () => task('The second one')?.status === 'done' && !!s.last('ada', 'gong'), drop });
      await s.step('ada clears the finished tasks', () => s.send('ada', { t: 'queue.clear' }), { until: () => !!s.last('ada', 'queue') && seen().length === 0, drop });
      await s.step('ada sends the worker home', () => s.send('ada', { t: 'worker.kill', workerId: id }), { until: () => !!s.last('ada', 'worker.remove') && !!s.last('ada', 'toast', (m) => /^(Deleted|Kept) /.test(String(m.text))), drop });
    },
  },
  {
    // ⚙️ Settings: the office's prompts and the worker everyone starts on.
    name: 'prompts',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      const told = () => !!s.last('ada', 'prompts');
      await s.step('ada rewrites the worktree note', () => s.send('ada', { t: 'prompts.set', id: 'queue.worktree', text: '  Commit, push, open the PR.\r\n' }), { until: told });
      await s.step('ada empties a prompt that can’t be empty', () => s.send('ada', { t: 'prompts.set', id: 'office.namer', text: ' ' }), { until: () => !!s.last('ada', 'toast') });
      await s.step('ada puts the default back', () => s.send('ada', { t: 'prompts.set', id: 'queue.worktree', text: null }), { until: told });
      await s.step('ada picks a worker nobody has', () => s.send('ada', { t: 'prompts.agent', choice: { provider: 'nope' } }), { until: () => !!s.last('ada', 'toast') });
      await s.step('ada picks Codex on high', () => s.send('ada', { t: 'prompts.agent', choice: { provider: 'codex', model: '', effort: 'high' } }), { until: told });
      await s.step('ada queues a task on the default worker', () => {
        s.send('ada', { t: 'queue.limit', maxWorkers: 0 });
        s.send('ada', { t: 'queue.add', prompt: 'A task' });
      }, { until: () => (s.last('ada', 'queue')?.state as { tasks: unknown[] } | undefined)?.tasks.length === 1 });
      await s.step('ada takes the pick off', () => s.send('ada', { t: 'prompts.agent', choice: null }), { until: told });
      // ⚙️ Settings' "go home once merged", which nobody's work here has.
      const merged = (on: boolean) => () => (s.last('ada', 'leaveOnMerge')?.state as { on?: boolean } | undefined)?.on === on && !!s.last('ada', 'toast');
      await s.step('ada sends workers home once their pull request merges', () => s.send('ada', { t: 'leaveOnMerge.set', on: true }), { until: merged(true) });
      await s.step('ada keeps them until they are sent home', () => s.send('ada', { t: 'leaveOnMerge.set', on: false }), { until: merged(false) });
    },
  },
  {
    // ⚙️ Settings' accounts window: inviting, roles, the shared password, revoking. Someone's own
    // Claude and GitHub sign-ins are looked up with whatever gh the machine has, so they're left out.
    name: 'accounts',
    async run(s) {
      const quiet = { drop: (m: Record<string, unknown>) => m.t === 'signins' };
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      await s.step('ada opens the accounts', () => s.send('ada', { t: 'accounts.get' }), { until: () => !!s.last('ada', 'accounts') });
      await s.step('ada asks for her own sign-ins on the shared password', () => s.send('ada', { t: 'signins.get' }), { until: () => !!s.last('ada', 'toast') });
      await s.step('ada invites Grace as an admin', () => s.send('ada', { t: 'accounts.invite', name: 'Grace', role: 'admin' }), { until: () => !!s.last('ada', 'accounts.invited') && !!s.last('ada', 'accounts') });
      const token = (s.last('ada', 'accounts.invited')?.invite as { token: string }).token;
      await s.step('grace joins with the invite', () => s.http('grace', 'POST', '/api/join', { token, name: 'Grace', password: 'a long password' }), { until: () => !!s.last('ada', 'accounts') });
      await s.step('grace comes in on alpha', () => s.enter('grace', at('alpha', 4, 2, 2)), { ...quiet, mask: elevator.mask });
      const grace = (s.last('ada', 'accounts')?.state as { accounts: { id: string; name: string }[] }).accounts.find((a) => a.name === 'Grace')!.id;
      await s.step('ada makes Grace a member', () => s.send('ada', { t: 'accounts.role', accountId: grace, role: 'member' }), { ...quiet, until: () => !!s.last('grace', 'me') });
      await s.step('grace, a member now, opens the accounts', () => s.send('grace', { t: 'accounts.get' }), { ...quiet, until: () => !!s.last('grace', 'toast') });
      await s.step('ada tries to switch off the shared password with no account of her own', () => s.send('ada', { t: 'accounts.shared', on: false }), { ...quiet, until: () => !!s.last('ada', 'toast') });
      await s.step('ada revokes Grace', () => s.send('ada', { t: 'accounts.revoke', accountId: grace }), { ...quiet, until: () => !!s.last('ada', 'accounts') });
    },
  },
  {
    // A /solo project: its worker is hired with the brief, and the run ends with its handoff.
    name: 'project',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type Run = { id: string; status: string; roles: { worker?: { id: string }; report?: string }[] };
      let run: Run | undefined;
      const seen = () => {
        const m = s.last('ada', 'project.run') ?? s.last('ada', 'project.info');
        if (m?.run) run = m.run as Run;
        return run;
      };
      const drop = (m: Record<string, unknown>) => m.t === 'screen' || String(m.t).startsWith('gh.');
      await s.step('ada looks at the project panel', () => s.send('ada', { t: 'project.inspect', floor: 'alpha' }), { until: () => !!s.last('ada', 'project.info') });
      await s.step('ada asks for an empty goal', () => s.send('ada', { t: 'project.start', floor: 'alpha', request: { mode: 'solo', goal: ' ', roles: [] } }), {
        until: () => !!s.last('ada', 'project.error'),
      });
      const request = { mode: 'solo', goal: 'Add a health check', roles: [{ role: 'Developer', focus: 'Plan, implement and verify the goal.', provider: 'claude' }] };
      await s.step('ada starts a solo project, and its worker sits down', () => s.send('ada', { t: 'project.start', floor: 'alpha', request }), {
        until: () => !!seen()?.roles[0].worker && !!s.last('ada', 'toast', (m) => String(m.text).startsWith('Project · ')) && taskNamed(s),
        drop,
      });
      await s.step('ada asks for a second one', () => s.send('ada', { t: 'project.start', floor: 'alpha', request }), { until: () => !!s.last('ada', 'project.error'), drop });
      const id = run!.id;
      const worker = run!.roles[0].worker!.id;
      await s.step('ada hands off for it', () => s.send('ada', { t: 'project.report', floor: 'alpha', id, worker, report: 'Done: /health returns ok.' }), {
        until: () => seen()?.status === 'done' && !!s.last('ada', 'toast', (m) => String(m.text).startsWith('All project reports')),
        drop,
      });
      await s.step('ada tries to stop the finished run', () => s.send('ada', { t: 'project.stop', floor: 'alpha', id }), { until: () => !!s.last('ada', 'project.error'), drop });
      await s.step('ada sends the worker home', () => s.send('ada', { t: 'worker.kill', workerId: worker }), {
        until: () => !!s.last('ada', 'worker.remove') && !!s.last('ada', 'toast', (m) => /^(Deleted|Kept) /.test(String(m.text))),
        drop,
      });
    },
  },
  {
    // DeepSeek Harness has no terminal: the office talks ACP to it and draws what it says itself.
    name: 'dsh',
    async run(s) {
      await s.step('ada comes in on alpha', () => s.enter('ada', at('alpha', 2, 2, 1)));
      type W = { id: string; provider?: string; status?: string };
      const worker = () => s.all('ada', 'worker.update').map((m) => m.worker as W).findLast((w) => w.provider === 'dsh');
      let id = '';
      const status = (want: string, text: string) => () => {
        const w = worker();
        if (w) id = w.id;
        return w?.status === want && !!s.last('ada', 'screen', (m) => m.workerId === id && JSON.stringify(m.lines).includes(text));
      };
      await s.step('ada hires a DSH worker to run the tests, and it asks to run them', () => s.send('ada', { t: 'worker.spawn', deskId: 'desk-1', prompt: 'run the tests', provider: 'dsh', effort: 'xhigh' }), {
        until: status('needs_input', 'Waiting for approval'),
      });
      const hired = id;
      await s.step('ada opens its terminal', () => s.send('ada', { t: 'worker.attach', workerId: hired }));
      await s.step('ada presses Enter: allow once', () => s.send('ada', { t: 'term.input', workerId: hired, data: '\r' }), { until: status('done', 'Worked') });
      await s.step('ada types a prompt and rejects with Escape', () => {
        s.send('ada', { t: 'term.input', workerId: hired, data: 'again' });
        s.send('ada', { t: 'term.input', workerId: hired, data: '\r' });
      }, { until: status('needs_input', 'again') });
      await s.step('Escape', () => s.send('ada', { t: 'term.input', workerId: hired, data: '\x1b' }), { until: status('done', 'permission answered: reject-once') });
      await s.step('ada sends it home', () => s.send('ada', { t: 'worker.kill', workerId: hired }), { until: () => s.all('ada', 'worker.remove').length === 1 });
    },
  },
];
