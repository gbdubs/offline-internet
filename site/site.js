// Set this to the published Apple silicon DMG URL when a release is available.
const installer = '';

const one = selector => document.querySelector(selector);
const all = selector => document.querySelectorAll(selector);
const variant = document.documentElement.dataset.design;
const headlines = {
  lake: ['The internet, ', 'offline.'],
  demo: ['Go offline. ', 'Stay curious.'],
  books: ['Keep the ', 'good parts.'],
  good: ['The good parts of the internet, ', 'offline.'],
  web: ['The web you love, ', 'offline.'],
  library: ['Your own ', 'offline library.'],
  best: ['The best of the internet, ', 'offline.']
};
const headline = params.get('headline');
const line = Object.hasOwn(headlines, headline) ? headline : (variant === 'lake' ? 'best' : variant);
if (line === variant) delete document.documentElement.dataset.line;
else document.documentElement.dataset.line = line;
const [lead, emphasis] = headlines[line];
const em = document.createElement('em');
em.textContent = emphasis;
one('h1').replaceChildren(lead, em);

if (design === 'lake') {
  all('.scene source[type="image/avif"]').forEach(source => source.remove());
  one('.scene source').srcset = 'assets/lake-small.webp';
  one('.landscape').src = 'assets/lake.webp';
} else if (variant === 'demo') {
  one('.summary').textContent = 'Ark is a free Mac app that saves Wikipedia, maps, books, and guides. Download them once and search even when the Wi-Fi goes out.';
  // The compact opening uses just the query names inside its browser.
  const terms = one('.scenarios');
  terms.className = 'terms';
  for (const button of terms.children) button.textContent = button.dataset.search;
  one('.search').after(terms);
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
    if (installer) location.assign(installer);
    else one('#availability').showModal();
  });
});

function preview(source, title, description, image, benefit) {
  const dialog = one('#preview');
  // Reuse loaded covers. Changing src here can trigger a revalidation while offline.
  for (const cover of dialog.querySelectorAll('img')) {
    cover.hidden = cover !== image;
  }
  one('#preview-title').textContent = title;
  dialog.querySelector('.source').textContent = source;
  const lead = dialog.querySelector('.benefit');
  lead.hidden = !benefit;
  lead.textContent = benefit || '';
  dialog.querySelector('.description').textContent = description;
  dialog.showModal();
}

// The tools and the power outage guides come with Ark.
const tools = {
  maps: {
    title: 'Maps',
    benefit: 'Find your way beyond cell service.',
    description: 'Save detailed maps from OpenStreetMap before you go. Find a trailhead, mark your campsite, and measure how far you’ll walk.'
  },
  calculator: {
    title: 'Calculator',
    benefit: 'Convert units and see the math step by step.',
    description: 'Type “5 miles to km” for a quick conversion, or work out how long your water supply will last. Change the number of hikers and Ark updates the answer.'
  },
  search: {
    title: 'Search',
    benefit: 'Search your whole library at once.',
    description: 'Type “Yosemite” to find a trail on the map, a Wikipedia article, and a book by John Muir, all in one place without Wi-Fi.'
  }
};
// Each cover represents one of the collections in catalog/catalog.json.
const collections = {
  maps: {
    title: 'Maps', source: 'OpenStreetMap contributors',
    benefit: 'Take a detailed map of your destination.',
    description: 'Save the area around a town or along your route. Zoom in to see side streets, footpaths, and landmarks without a signal.'
  },
  books: {
    title: 'Classic novels', source: 'Project Gutenberg',
    benefit: 'Fit about 170 novels in just 47 MB.',
    description: 'Start Pride and Prejudice at the gate, bookmark your page, and pick up where you left off in the air.'
  },
  poetry: {
    title: 'Classic poetry', source: 'Project Gutenberg',
    benefit: 'Read a poem or let Ark read it aloud.',
    description: 'Choose from about 110 books of verse, from Shakespeare’s sonnets to poems by Emily Dickinson and Walt Whitman.'
  },
  jazz: {
    title: 'Jazz & blues', source: 'the Internet Archive and the Library of Congress',
    benefit: 'Listen to early jazz and blues without streaming.',
    description: 'Play Bessie Smith’s “Downhearted Blues” or shuffle all 58 recordings from 1917 to 1925. The music keeps playing while you read.'
  },
  wiki: {
    title: 'Wikipedia', source: 'Wikipedia contributors',
    benefit: 'Keep all of English Wikipedia on your Mac.',
    description: 'Follow links from one article to the next, even in airplane mode. Short on space? Start with 50,000 popular articles.'
  },
  science: {
    title: 'Science textbooks', source: 'OpenStax at Rice University',
    benefit: 'Study offline with five full college textbooks.',
    description: 'See how a lens bends light or how the heart pumps blood. Follow the diagrams, then test yourself with practice problems.'
  },
  code: {
    title: 'Coding Q&A', source: 'the Stack Overflow community',
    benefit: 'Get unstuck when you’re coding offline.',
    description: 'Search for an error message, compare fixes other programmers have tried, and see working examples of the code.'
  },
  repair: {
    title: 'Repair guides', source: 'iFixit',
    benefit: 'Fix phones, laptops, and appliances yourself.',
    description: 'Replacing a phone battery? Find the guide for your phone, check which tools you need, and follow the illustrated steps at your workbench.'
  },
  health: {
    title: 'Health reference', source: 'MedlinePlus at the U.S. National Library of Medicine',
    benefit: 'Understand medical terms in plain English.',
    description: 'Look up what a blood test measures, why a doctor might order it, or which side effects to ask about before starting a medicine.'
  },
  power: {
    title: 'Without power',
    benefit: 'Know what to do when the lights go out.',
    description: 'Ark comes with about 120 short guides. Check how long food stays safe in the fridge, open a garage door by hand, or stretch your phone’s battery life.'
  },
  garden: {
    title: 'Gardenology', source: 'Gardenology contributors',
    benefit: 'Find the right spot for a new plant.',
    description: 'Look up the name on a nursery tag in this plant encyclopedia. Check how much sun the plant likes and what soil it grows best in.'
  },
  recipes: {
    title: 'Recipes', source: 'Public Domain Recipes',
    benefit: 'Keep hundreds of recipes in your kitchen.',
    description: 'Find a quick dinner like garlic spaghetti or spend a weekend baking sourdough. The ingredients and instructions are saved together on your Mac.'
  },
  canning: {
    title: 'Home canning', source: 'the U.S. Department of Agriculture',
    benefit: 'Preserve your harvest with tested recipes.',
    description: 'Use the Complete Guide to Home Canning to make jam, pickles, or canned tomatoes. Check the right processing time for your elevation.'
  }
};

const loadCovers = [];
function shelfButton(key, isTool = false) {
  const {title, source, description, benefit} = isTool ? tools[key] : collections[key];
  const button = document.createElement('button');
  button.type = 'button';
  button.dataset[isTool ? 'tool' : 'book'] = key;
  button.setAttribute('aria-label', 'Explore ' + title);
  button.setAttribute('aria-haspopup', 'dialog');
  const cover = document.createElement('img');
  cover.fetchPriority = 'low';
  cover.alt = '';
  button.append(cover);
  if (isTool) {
    cover.className = 'app-icon';
    button.append(title);
  }
  const detail = cover.cloneNode();
  detail.hidden = true;
  one('#preview').prepend(detail);
  const src = 'assets/' + (isTool ? 'app-' + key + '.svg' : key + '.webp');
  loadCovers.push(() => { cover.src = detail.src = src; });
  button.addEventListener('click', () => preview(source ? 'From ' + source : 'Built into Ark',
    title, description, detail, benefit));
  return button;
}

const shelves = {
  'Science & reference': ['wiki', 'science', 'code'],
  'Applications': Object.keys(tools),
  'Literature & music': ['books', 'poetry', 'jazz'],
  'Kitchen & garden': ['garden', 'recipes', 'canning'],
  'Emergency preparedness': ['repair', 'health', 'power']
};
for (const [topic, keys] of Object.entries(shelves)) {
  const shelf = document.createElement('section');
  const label = document.createElement('h3');
  label.textContent = topic;
  shelf.append(label);
  for (const key of keys) shelf.append(shelfButton(key, topic === 'Applications'));
  one('.bookcase').append(shelf);
}
if (variant === 'books') {
  one('.shelf').append(...['health', 'maps', 'wiki', 'books', 'repair'].map(key => shelfButton(key)));
}

// Reserve the shelves now, then load their covers and dialog copies together.
// Native lazy loading can request the entire library on the opening screen.
function revealArt(section) {
  section.removeAttribute('data-defer');
  if (section.id === 'library') loadCovers.forEach(load => load());
}
if (variant === 'books' || !('IntersectionObserver' in window)) {
  all('[data-defer]').forEach(revealArt);
} else {
  const artwork = new IntersectionObserver(entries => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue;
      revealArt(entry.target);
      artwork.unobserve(entry.target);
    }
  }, { rootMargin: '800px 0px' });
  all('[data-defer]').forEach(section => artwork.observe(section));
}

const prompts = all('.prompts p');
const topics = all('.topics button');
topics.forEach((topic, index) => topic.addEventListener('click', () => {
  topics.forEach((button, i) => {
    button.setAttribute('aria-pressed', i === index);
    prompts[i].setAttribute('aria-hidden', i !== index);
    document.getElementById(button.dataset.stars).classList.toggle('active', i === index);
  });
}));

// Handwritten examples and brief excerpts, searchable entirely in this page.
const samples = [
  ['Lower Yosemite Fall Trail', 'OpenStreetMap', 'map', 'This one-mile loop starts near Yosemite Valley Lodge and leads to a footbridge below the falls. With the map saved in Ark, you can find the trailhead without a signal.', 'maps'],
  ['Yosemite National Park', 'Wikipedia', 'mountain', 'California’s Yosemite National Park is known for its granite cliffs, waterfalls, and giant sequoias. Glaciers carved the U-shaped valley that runs through its center.', 'park'],
  ['The Yosemite', 'John Muir · Project Gutenberg', 'book', 'John Muir’s 1912 book explores the park’s glaciers, forests, and trails.', 'muir'],
  ['How long food in the fridge stays safe without power', 'Without power · Food and cooking', 'bolt', 'A closed fridge keeps food cold for about 4 hours. Keep the door shut, check the temperature, and throw out perishable food after 4 hours without power.', '', 'power outage'],
  ['How to make a phone battery last in an outage', 'Without power · Staying in touch', 'bolt', 'Charge your phone before the outage, then cut its power use. Dim the screen, turn off what you do not need, and save calls for when they matter.', '', 'power outage'],
  ['Choosing a radio for emergencies', 'Without power · Staying in touch', 'bolt', 'Get a battery or hand-crank radio that receives NOAA Weather Radio with a tone alert, and keep spare batteries with it.', '', 'power outage'],
  ['Moby-Dick', 'Herman Melville · Project Gutenberg', 'book', '“Call me Ishmael. Some years ago—never mind how long precisely—having little or no money in my purse, and nothing particular to interest me on shore, I thought I would sail about a little and see the watery part of the world.”', 'books', 'novels whale'],
  ['Pride and Prejudice', 'Jane Austen · Project Gutenberg', 'book', '“It is a truth universally acknowledged, that a single man in possession of a good fortune, must be in want of a wife.”', '', 'novels'],
  ['A Tale of Two Cities', 'Charles Dickens · Project Gutenberg', 'book', '“It was the best of times, it was the worst of times, it was the age of wisdom, it was the age of foolishness…”', '', 'novels']
];

const [searchTab, libraryTab] = all('.toolbar button');
const search = one('.search input');
const results = one('#results');
const terms = all('[data-search]');
function showResults() {
  const library = libraryTab.getAttribute('aria-pressed') === 'true';
  const query = library ? '' : search.value.trim().toLowerCase();
  const matches = samples.filter(([title, source, , , , tags]) =>
    [title, source, tags].join(' ').toLowerCase().includes(query));
  terms.forEach(el => el.setAttribute('aria-pressed', el.dataset.search.toLowerCase() === query));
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
  if (!matches.length) results.textContent = 'No matches in this sample library. Try “Yosemite” or “Novels”.';
}

function switchTab(library) {
  searchTab.setAttribute('aria-pressed', !library);
  libraryTab.setAttribute('aria-pressed', library);
  one('.search').hidden = library;
  if (variant === 'demo') one('.terms').hidden = library;
  showResults();
}
searchTab.addEventListener('click', () => switchTab(false));
libraryTab.addEventListener('click', () => switchTab(true));
terms.forEach(el => el.addEventListener('click', () => {
  search.value = el.dataset.search;
  switchTab(false);
}));
search.addEventListener('input', showResults);
showResults();
