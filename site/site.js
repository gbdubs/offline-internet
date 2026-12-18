// Set this to the published universal DMG URL when a release is available.
const installer = '';

const one = selector => document.querySelector(selector);
const all = selector => document.querySelectorAll(selector);
const variant = document.documentElement.dataset.design;
const headlines = {
  lake: ['The internet, ', 'offline.'],
  demo: ['Go offline. ', 'Stay curious.'],
  books: ['Keep the ', 'good parts.']
};
const headline = params.get('headline');
if (Object.hasOwn(headlines, headline) && headline !== variant) document.documentElement.dataset.line = headline;
const [lead, emphasis] = headlines[document.documentElement.dataset.line || variant];
const em = document.createElement('em');
em.textContent = emphasis;
one('h1').replaceChildren(lead, em);

if (variant === 'demo') {
  one('.summary').textContent = 'Ark is a free Mac app that saves Wikipedia, maps, books, and guides. Download them once and search even when the Wi-Fi goes out.';
  one('.intro').append(one('.demo'));
  one('.try').remove();
} else if (variant === 'books') {
  one('.summary').textContent = 'Build a searchable offline library on your Mac with Ark. Save maps for your next hike, guides for a blackout, or a book for a quiet night.';
  const fan = document.createElement('div');
  fan.className = 'shelf';
  one('.intro').append(fan);
}

function ic(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  const use = document.createElementNS(svg.namespaceURI, 'use');
  use.setAttribute('href', '#i-' + name);
  svg.setAttribute('class', 'icon i-' + name);
  svg.setAttribute('aria-hidden', 'true');
  svg.append(use);
  return svg;
}
all('[data-icon]').forEach(el => el.replaceWith(ic(el.dataset.icon)));
all('summary').forEach(el => el.append(ic('plus')));

if (variant === 'lake') {
  const pause = one('.pause');
  pause.hidden = false;
  pause.addEventListener('click', () => {
    const stopped = document.body.classList.toggle('paused');
    pause.setAttribute('aria-label', stopped ? 'Play animation' : 'Pause animation');
    pause.replaceChildren(ic(stopped ? 'play' : 'pause'));
  });
}

all('dialog').forEach(dialog => {
  dialog.querySelector('.close').addEventListener('click', () => dialog.close());
  dialog.addEventListener('click', event => {
    if (event.target !== dialog) return;
    const box = dialog.getBoundingClientRect();
    if (event.clientX < box.left || event.clientX > box.right ||
        event.clientY < box.top || event.clientY > box.bottom) dialog.close();
  });
});

all('[data-get]').forEach(link => {
  link.addEventListener('click', event => {
    event.preventDefault();
    one('#preview').close();
    if (installer) location.assign(installer);
    else one('#availability').showModal();
  });
});

function preview(source, title, description, image, offline) {
  const dialog = one('#preview');
  // Reuse loaded covers. Changing src here can trigger a revalidation while offline.
  for (const cover of dialog.querySelectorAll('img')) {
    cover.hidden = cover.dataset.cover !== image;
  }
  one('#preview-title').textContent = title;
  dialog.querySelector('.source').textContent = source;
  dialog.querySelector('.description').textContent = description;
  dialog.querySelector('.offline').hidden = !offline;
  dialog.querySelector('.offline span').textContent = offline || '';
  dialog.showModal();
}

// Each cover represents one of the collections in catalog/catalog.json.
const collections = {
  maps: {
    title: 'Maps', source: 'OpenStreetMap contributors',
    description: 'Street maps with roads, paths, buildings, and landmarks. Choose the regions you want before you go.',
    offline: 'Find a town, trace a route, and pin your campsite on the map.'
  },
  trails: {
    title: 'Public lands trails', source: 'the U.S. Forest Service, Bureau of Land Management, and Recreation.gov',
    description: 'A directory of named trails on U.S. public lands, with points along longer routes.',
    offline: 'Look up a trail by name and see where it runs on your saved map.'
  },
  travel: {
    title: 'Travel guides', source: 'Wikivoyage contributors, via Kiwix',
    description: 'Travelers’ guides to cities, countries, and regions. Save the world edition or just Europe.',
    offline: 'Read up on local customs, find sights to visit, and check how to get around when you arrive.'
  },
  books: {
    title: 'Classic novels', source: 'Project Gutenberg',
    description: 'About 170 books in plain text, from Jane Austen’s Pride and Prejudice to Herman Melville’s Moby-Dick.',
    offline: 'Start a novel on a long flight or search the text for a line you half remember.'
  },
  poetry: {
    title: 'Classic poetry', source: 'Project Gutenberg',
    description: 'About 110 books of verse, including collections by Emily Dickinson, Walt Whitman, and John Keats.',
    offline: 'Look up a favorite poet or read a whole anthology away from the web.'
  },
  jazz: {
    title: 'Jazz & blues', source: 'the Internet Archive and the Library of Congress',
    description: '58 recordings from 1917 to 1925, transferred from 78 rpm records to small MP3 files.',
    offline: 'Listen to Bessie Smith, Ma Rainey, and King Oliver’s Creole Jazz Band without streaming.'
  },
  wiki: {
    title: 'Wikipedia', source: 'Wikipedia contributors, via Kiwix',
    description: 'The English encyclopedia. Pick a selection of popular articles or save the whole thing, with or without pictures.',
    offline: 'Look up a mountain you just climbed, then follow links to other saved articles about its geology.'
  },
  science: {
    title: 'Science textbooks', source: 'OpenStax, Rice University',
    description: 'College textbooks in PDF, covering physics, chemistry, biology, anatomy and physiology, and microbiology.',
    offline: 'Study a chapter, check a diagram, or work through practice problems on your Mac.'
  },
  code: {
    title: 'Coding Q&A', source: 'the Stack Overflow community, via Kiwix',
    description: 'An archive of questions and answers from programmers. This is one of the larger collections.',
    offline: 'Search for an error message and compare solutions while you work on a project.'
  },
  repair: {
    title: 'Repair guides', source: 'iFixit, via Kiwix',
    description: 'Step-by-step instructions for fixing phones, computers, appliances, and more.',
    offline: 'Find your model, check the tools you’ll need, and follow the steps at your workbench.'
  },
  health: {
    title: 'Health reference', source: 'MedlinePlus, U.S. National Library of Medicine',
    description: 'Plain-language information on health conditions, medicines, supplements, and medical tests.',
    offline: 'Look up a medical term or read about a test before your appointment.'
  },
  power: {
    title: 'Without power', source: 'Ark, with sources in each article',
    description: 'About 120 short guides to getting through a power outage. They come with Ark.',
    offline: 'Check how long food stays cold in the fridge or how to make a phone battery last.'
  }
};

function bookButton(key) {
  const {title, source, description, offline} = collections[key];
  const book = document.createElement('button');
  book.type = 'button';
  book.dataset.book = key;
  book.setAttribute('aria-label', 'Explore ' + title);
  book.setAttribute('aria-haspopup', 'dialog');
  const cover = document.createElement('img');
  cover.fetchPriority = 'low';
  cover.src = 'assets/' + key + '.webp';
  cover.alt = '';
  book.append(cover);
  book.addEventListener('click', () => preview('From ' + source, title, description, key, offline));
  return book;
}

const shelves = {
  'Travel & outdoors': ['maps', 'trails', 'travel'],
  'Literature & music': ['books', 'poetry', 'jazz'],
  'Science & reference': ['wiki', 'science', 'code'],
  'Everyday essentials': ['repair', 'health', 'power']
};
for (const [topic, keys] of Object.entries(shelves)) {
  const shelf = document.createElement('section');
  const label = document.createElement('h3');
  label.textContent = topic;
  const books = keys.map(bookButton);
  shelf.append(label, ...books);
  one('.bookcase').append(shelf);
  for (const book of books) {
    const cover = book.querySelector('img').cloneNode();
    cover.dataset.cover = book.dataset.book;
    cover.hidden = true;
    one('#preview').prepend(cover);
  }
}
if (variant === 'books') {
  one('.shelf').append(...['health', 'maps', 'wiki', 'books', 'repair'].map(bookButton));
}

const prompts = all('.prompts p');
const topics = all('.topics button');
topics.forEach((topic, index) => topic.addEventListener('click', () => {
  topics.forEach((button, i) => {
    button.setAttribute('aria-pressed', i === index);
    prompts[i].hidden = i !== index;
    document.getElementById(button.dataset.stars).toggleAttribute('hidden', i !== index);
  });
}));

// Handwritten examples and brief excerpts, searchable entirely in this page.
const samples = [
  ['Yosemite National Park', 'Wikipedia', 'mountain', 'California’s Yosemite National Park is known for its granite cliffs, waterfalls, and giant sequoias. Glaciers carved the U-shaped valley that runs through its center.', 'park'],
  ['Yosemite Valley', 'OpenStreetMap', 'map', 'Yosemite Valley, Mariposa County, California. In Ark you can explore a saved map of the valley, find the trailhead for Lower Yosemite Fall, and mark your campsite.', 'maps'],
  ['The Yosemite', 'John Muir · Project Gutenberg', 'book', 'John Muir’s 1912 book explores the park’s glaciers, forests, and trails.', 'muir'],
  ['How long food in the fridge stays safe without power', 'Without power · Food and cooking', 'bolt', 'A closed fridge keeps food cold for about 4 hours. Keep the door shut, check the temperature, and throw out perishable food after 4 hours without power.', '', 'power outage'],
  ['How to make a phone battery last in an outage', 'Without power · Staying in touch', 'bolt', 'Charge your phone before the outage, then cut its power use. Dim the screen, turn off what you do not need, and save calls for when they matter.', '', 'power outage'],
  ['Choosing a radio for emergencies', 'Without power · Staying in touch', 'bolt', 'Get a battery or hand-crank radio that receives NOAA Weather Radio with a tone alert, and keep spare batteries with it.', '', 'power outage'],
  ['Moby-Dick', 'Herman Melville · Project Gutenberg', 'book', '“Call me Ishmael. Some years ago—never mind how long precisely—having little or no money in my purse, and nothing particular to interest me on shore, I thought I would sail about a little and see the watery part of the world.”', 'books', 'novels whale'],
  ['Pride and Prejudice', 'Jane Austen · Project Gutenberg', 'book', '“It is a truth universally acknowledged, that a single man in possession of a good fortune, must be in want of a wife.”', '', 'novels'],
  ['A Tale of Two Cities', 'Charles Dickens · Project Gutenberg', 'book', '“It was the best of times, it was the worst of times, it was the age of wisdom, it was the age of foolishness…”', '', 'novels']
];

const wifi = one('#wifi');
const search = one('.search input');
const results = one('#results');
const terms = all('.terms button');
function showResults() {
  const query = search.value.trim().toLowerCase();
  const matches = samples.filter(([title, source, , , , tags]) =>
    [title, source, tags].join(' ').toLowerCase().includes(query));
  terms.forEach(el => el.setAttribute('aria-pressed', el.textContent.toLowerCase() === query));
  results.replaceChildren();
  results.scrollTop = 0;
  for (const [title, source, icon, excerpt, image] of matches) {
    const row = document.createElement('button');
    row.type = 'button';
    const art = document.createElement('span');
    art.className = 'thumb ' + image;
    if (!image) art.append(ic(icon));
    const label = document.createElement('span');
    const small = document.createElement('small');
    small.textContent = source;
    label.append(title, small);
    row.append(art, label, ic('arrow-right'));
    row.addEventListener('click', () => preview('Sample · ' + source, title, excerpt));
    results.append(row);
  }
  if (!matches.length) results.textContent = 'No matches in this nine-item demo. Try one of the searches above.';
  const online = wifi.getAttribute('aria-checked') === 'true';
  one('#state').textContent = online ? 'on' : 'off';
  one('.status').textContent = online ? 'Try turning off Wi-Fi in this demo' :
    'Offline demo · ' + matches.length + (matches.length === 1 ? ' result' : ' results') + ' on this device';
}
wifi.addEventListener('click', () => {
  wifi.setAttribute('aria-checked', wifi.getAttribute('aria-checked') !== 'true');
  showResults();
});
terms.forEach(el => el.addEventListener('click', () => {
  search.value = el.textContent;
  showResults();
}));
search.addEventListener('input', showResults);
showResults();
