"use strict";

// Take consecutive examples and wrap at the end. Keep only a position per
// list and profile, never the user's question, page, topic or sheet.
const arkIdeas = (() => {
  const positions = new Map();
  function rotate(name, items, count = 1) {
    const key = "ark.ideas." + name;
    if (!items.length) return [];
    let start = positions.get(key);
    if (start === undefined) {
      try { start = Number(profileLocal.getItem(key)); } catch {}
    }
    if (!Number.isSafeInteger(start) || start < 0 || start >= items.length) start = 0;
    const batch = items.slice(start).concat(items.slice(0, start)).slice(0, count);
    const next = (start + batch.length) % items.length;
    try { profileLocal.setItem(key, String(next)); positions.delete(key); } catch { positions.set(key, next); }
    return batch;
  }

  // Neighboring examples cover different tasks so a small set has variety.
  const pools = {
    ask: [
      "Which vegetables can I grow in a shady garden?",
      "Why do some radio stations come in better at night?",
      "Make a packing checklist for a rainy day hike.",
      "How can I save an Ark article to read again?",
      "How do contour lines show a steep hill?",
      "Explain how a solar panel works in plain English.",
      "Plan three meals using beans, rice and onions.",
      "Quiz me on the phases of the Moon, one question at a time.",
      "How do I measure the diameter and pitch of a screw?",
      "What’s the difference between watts and watt-hours?",
      "Find a beginner’s guide to composting in my library.",
      "Write a short story about a lighthouse keeper.",
      "How can I keep track of which seeds I’ve planted?",
      "Show me how a compass and a paper map work together.",
      "How can I search just one collection in Ark?",
      "Compare wool and cotton for hiking socks.",
      "Explain fractions by dividing a pizza six ways.",
      "Draft a friendly invitation to a neighborhood potluck.",
      "Make a calculator for a 60 W lamp used 4 hours a day.",
      "What makes bread dough rise?",
      "How do I download maps for a trip in Ark?",
      "Give me a five-minute Spanish lesson about directions.",
      "What should a backup caretaker know about my hens?",
      "Make a table comparing drip irrigation and hand watering.",
      "Why does the North Star stay in the same place?",
      "Give me three ways to organize a shared tool shed.",
      "Teach me a JavaScript loop I can run in Learn.",
      "How do clouds form? Explain it to a ten-year-old.",
      "What can I do in Ark without an internet connection?",
      "How can I measure rainfall with a straight-sided jar?",
      "Compare raised beds with growing directly in the ground.",
      "Find sources on the water cycle and summarize them.",
      "Write a polite note asking to borrow a neighbor’s ladder.",
      "Make a calculator to scale a recipe from 4 to 7 servings.",
      "How do I print part of a document in Ark?",
      "What’s a good way to practice estimating distances?",
      "Give me a simple daily log for collecting eggs.",
      "Explain why batteries in a drawer lose charge over time.",
      "Teach me to recognize a sonnet using a short example.",
      "How do I use Ark to read a page aloud?",
      "Why does the Moon look bigger near the horizon?",
      "How do I sew on a loose button?",
      "Explain fractions using a clock.",
      "Find a beginner’s guide to reading sheet music.",
      "What’s the difference between a moth and a butterfly?",
      "Write a four-line poem about a noisy kitchen.",
      "What does my library say about glaciers?",
      "Teach me three ways to say hello in Italian.",
      "Find two sources on the history of paper.",
      "How do I turn on offline mode in Ark?",
      "How do I save a conversation as a document in Ark?",
      "Compare a simile and a metaphor using the same scene.",
    ],
    page: [
      "Summarize this page in three sentences.",
      "Which terms on this page might a beginner need explained?",
      "What question does this page answer?",
      "Quiz me on this page, one question at a time.",
      "Outline this page with short headings.",
      "Explain the main idea using an everyday example.",
      "Make five flashcards from this page.",
      "What does this page leave unexplained?",
      "Pull out the most important details and say why they matter.",
      "Turn this page into a short FAQ.",
      "What should I read next to understand this better?",
      "Restate the opening paragraph in simpler language.",
      "Give me three questions to discuss after reading this.",
      "What should I remember tomorrow from this page?",
      "Find one key passage and explain it in your own words.",
      "Write a one-minute introduction to this page.",
      "Find another article on this topic in my library.",
    ],
    file: [
      "Summarize the attached material in five bullet points.",
      "Pull out the dates and what each one refers to.",
      "Make a short outline of the attached material.",
      "Which details in the attachment should I double-check?",
      "Explain the main point in everyday language.",
      "Make a glossary of terms from the attachment.",
      "List any tasks mentioned and who is responsible.",
      "Turn the key points into study questions.",
      "What questions does the attachment leave unanswered?",
      "Group the key numbers by what they measure.",
      "Write a one-paragraph introduction to the attached material.",
      "Find three important quotes and explain each one.",
      "Make a short index of topics covered in the attachment.",
    ],
    photo: [
      "Write concise alt text for the photo.",
      "What text can you read? Mark unclear words.",
      "List the objects you can see in the picture.",
      "Describe the foreground and background separately.",
      "Suggest three short captions for the photo.",
      "Describe the colors and lighting in the picture.",
      "Which details are hard to make out?",
      "What shapes and patterns stand out?",
      "Describe where the main objects are in relation to each other.",
      "What details would be worth getting a closer photo of?",
      "Write a short scene inspired by this picture.",
    ],
    draft: [
      "How long will 36 L last four people at 3 L each per day?",
      "Scale 450 g flour and 300 mL water from 6 servings to 10.",
      "How much energy do four 8 W lamps use in 5 hours?",
      "How many 25 L bags of soil fill a 2 m × 1 m bed 15 cm deep?",
      "Convert 5 ft 8 in to centimeters.",
      "How long is a 14 km walk at 4 km/h with two 15-minute breaks?",
      "Find the mean and range of 12, 18, 9 and 15 mm of rain.",
      "How many full 350 mL jars can I fill from 8 L? What’s left?",
      "Compare 750 g for $6 with 1.2 kg for $9 by cost per kg.",
      "What date is six weeks from today?",
      "How much fuel for 360 miles at 30 mpg plus a 15% reserve?",
      "At 20 pages per day, how many days will it take to read 340 pages?",
      "How many liters fall on a 40 m² roof in 12 mm of rain?",
      "Add 10% for offcuts to 18 lengths of 65 cm. Show meters and feet.",
      "Convert 375 °F to °C.",
      "How long can a 500 Wh battery run a 40 W fan at 85% efficiency?",
      "How many 12-egg cartons do I need for 86 eggs?",
      "How much paint for two coats on 45 m² at 10 m² per liter?",
      "Split a $96 bill plus 18% tip equally among 5 people.",
      "How many minutes to fill 75 L at 6 L/min?",
      "How many 4 m lengths can I cut from 20 m of hose if I set aside 2 m?",
      "Compare a 20 W lamp with a 7 W lamp over 4 hours a day for 30 days.",
      "Find the diagonal of a rectangle 3 m by 4 m.",
      "How many days will 9 kg of oats last at 300 g per day?",
      "How far can I cycle at 15 km/h for 90 minutes?",
      "How many boxes of 12 do I need for 85 mugs?",
      "How long will 6 kg of clay last at 250 g per day?",
      "What’s $48 after 25% off and 6% sales tax?",
      "How many 35 cm ribbons can I cut from 8 m?",
      "Split $210 for lodging and $63 for food among 7 friends.",
      "How many pages a day to finish 315 pages in 12 days?",
      "How many hours is 25 minutes of practice, 5 days a week for 6 weeks?",
      "How much yarn for 9 hats at 80 m each, plus 10% extra?",
      "What date is 45 days after April 3, 2027?",
      "Average my lap times of 82, 79, 85 and 78 seconds.",
      "What’s the percentage increase from 240 to 306 people?",
    ],
    revise: [
      "Put the numbers I can change at the top.",
      "Give each result a plain-language label.",
      "Add a note explaining what this calculation works out.",
      "Group related steps under short headings.",
      "Spell out abbreviated names.",
      "Separate the inputs, steps and final answer.",
      "Add a note showing what I can change.",
      "Let me change each repeated input in one place.",
      "Give each adjustable value its own line.",
      "Make a second version with the first quantity doubled.",
      "Break the longest formula into smaller steps.",
      "Name any intermediate result used more than once.",
      "Explain how the final answer follows from the steps.",
      "Mark any estimates in the notes.",
      "Add a note explaining the units in the answer.",
      "Keep full precision until the final step.",
      "Show the original result alongside a rounded one where useful.",
      "Simplify this without changing the answer.",
      "Add a brief example of how to reuse this calculation.",
    ],
    help: [
      ["Explain simply", "Explain this topic in everyday language."],
      ["First steps", "What should I know first, and why?"],
      ["Show an example", "Give me a practical example."],
      ["Quick summary", "Summarize the three most useful things to know."],
      ["When it matters", "Give me a situation where this information matters."],
      ["In one sentence", "What is the main point in one sentence?"],
      ["Checklist", "Make a short checklist of things to remember."],
      ["Learn the terms", "Explain the unfamiliar terms on this page."],
      ["Common mistakes", "What might a beginner misunderstand?"],
      ["What to check", "Which details should I double-check before relying on this?"],
      ["Questions and answers", "Turn the main ideas into three questions and answers."],
      ["Quiz me", "Ask me one question to check my understanding."],
      ["Limits", "Which limits or exceptions does the page mention?"],
      ["Key takeaway", "Which detail on this page is easiest to overlook?"],
    ],
    lesson: [
      ["Start from scratch", "Start from the basics and quiz me at the end."],
      ["Worked example", "Walk me through one example and explain each choice."],
      ["Check my level", "Ask what I already know before teaching me."],
      ["Use an analogy", "Explain it with an everyday analogy and its limits."],
      ["Key terms", "Define three important terms with examples."],
      ["Two-minute lesson", "Give me a two-minute overview in plain language."],
      ["Compare examples", "Show how changing one detail changes the answer."],
      ["Predict the next step", "Pause halfway through and ask what comes next."],
      ["Explain why", "Explain why the main idea works, using a simple example."],
      ["Beginner mistakes", "Show me a common mistake and how to catch it."],
      ["Guided practice", "Give me a five-minute exercise with one hint at a time."],
      ["Teach it back", "Ask me to explain the idea, then check my explanation."],
      ["Quiz me", "Ask three review questions, one at a time."],
      ["Apply it", "Give me a new situation where I can use this skill."],
      ["Discussion", "Teach the main idea and give me two questions to discuss with a partner."],
      ["Study notes", "Make a short lesson with headings and a glossary at the end."],
      ["Recap", "End the lesson with a three-point summary."],
    ],
    plan: [
      ["20 minutes", "Fit the reading and practice into 20 minutes."],
      ["Five sessions", "Plan five short sessions with one exercise each."],
      ["Prerequisites", "Identify what I should know first and how to check it."],
      ["Build vocabulary", "Give me five terms to explain in my own words."],
      ["Reading order", "Order three readings from easiest to hardest."],
      ["Compare sources", "Find two explanations and give me comparison questions."],
      ["Learn by example", "Start with a worked example, then give me a similar problem."],
      ["Weekend project", "Build a weekend plan around a small paper-based project."],
      ["Three challenges", "Give me three increasingly difficult exercises."],
      ["Weekly review", "Plan a week of daily recall practice."],
      ["Teach someone", "Help me prepare a five-minute lesson on this topic."],
      ["Clear up confusion", "Pick a common misunderstanding and help me test it."],
      ["Quiz first", "Start with a question and use my answer to decide what to study next."],
      ["Go deeper", "Assume I know the basics and give me a challenge."],
      ["Broaden the search", "If sources are scarce, suggest broader terms and an exercise."],
    ],
    topics: [
      "soil", "laying hens", "programming", "compass",
      "solar", "livestock", "first aid", "home repair",
      "radio", "rabbits", "navigation", "growing food",
      "foraging", "power", "shelter", "water",
      "battery", "wildlife", "agriculture", "coding",
      "chickens", "filtration", "electricity", "stars",
      "plants", "animal husbandry", "change Ark", "solar panels",
    ],
    code: [
      `// Add up the numbers from 1 to 10
let total = 0;
for (let n = 1; n <= 10; n++) {
  total += n;
}
print("The total is", total);`,
      `// Change the temperature to see which message prints
const degrees = 8;
if (degrees < 10) {
  print("Pack a jacket");
} else {
  print("Leave the jacket at home");
}`,
      `// Turn minutes into hours and minutes
const minutes = 135;
const hours = Math.floor(minutes / 60);
print(hours, "hours and", minutes % 60, "minutes");`,
      `// How many names start with A?
const names = ["Ali", "Ben", "Ada", "Mina"];
const matches = names.filter(name => name.startsWith("A"));
print(matches, matches.length);`,
      `// Draw a staircase one row at a time
for (let row = 1; row <= 5; row++) {
  print("#".repeat(row));
}`,
      `// Make a reusable function for area
function area(width, height) {
  return width * height;
}
print("Small bed", area(2, 3));
print("Large bed", area(4, 5));`,
      `// Find the longest word in a sentence
let longest = "";
for (const word of "A stream winds through the valley".split(" ")) {
  if (word.length > longest.length) longest = word;
}
print(longest);`,
      `// Count colors in a bag
const counts = {};
for (const color of ["red", "blue", "red", "green", "blue"]) {
  counts[color] = (counts[color] || 0) + 1;
}
print(counts);`,
      `// Double each item in a list
const amounts = [3, 7, 12];
const doubled = amounts.map(n => n * 2);
print("Original", amounts);
print("Doubled", doubled);`,
      `// Sort times from fastest to slowest
const seconds = [14, 9, 20, 12];
seconds.sort((a, b) => a - b);
print(seconds);
print("Fastest", seconds[0]);`,
      `// Split a snack evenly
const apples = 17;
const friends = 5;
print("Each gets", Math.floor(apples / friends));
print("Left over", apples % friends);`,
      `// Count down by twos
let n = 10;
while (n > 0) {
  print(n);
  n -= 2;
}
print("Go!");`,
      `// Try adding numbers and then strings
print(2 + 3);
print("2" + "3");`,
      `// Can everyone pair up?
const players = 7;
if (players % 2 === 0) {
  print("Everyone has a partner");
} else {
  print("One player left over");
}`,
    ],
    kiwix: [
      "Wikipedia en español", "woodworking", "TED solar system",
      "astronomy", "music theory", "travel guide",
      "children", "recipes", "3D printing",
      "gardening", "photography", "chess",
      "bicycles", "vector algebra", "Core Italian",
      "Khan Academy", "Linux", "knots",
      "Wiktionary", "physics", "history",
      "chemistry", "Wikibooks", "geography",
    ],
    along: [
      "fuel", "coffee", "trailhead",
      "bakery", "charging", "library",
      "camping", "groceries", "parking",
      "water", "restaurant", "bank",
      "lodging", "hardware", "market",
      "pharmacy", "lake", "toilet",
      "post office", "cafe", "hotel",
      "waterfall", "fast food", "clinic",
    ],
    formula: [
      "=6*7", "=A1+B1",
      "=24/4", "=A1-B1",
      "=2.5*4", "=A1*B1",
      "=(8+4)/2", "=SUM(A1:A2)",
      "=60-3*8", "=SUM(A1:B1)",
      "=80*0.15", "=SUM(A1:B2)",
      "=SUM(2,4,6)", "=SUM(A1,A2)/2",
      "=3*(4+5)", "=A2*3",
      "=120/60", "=SUM(A2,B2,5)",
    ],
    expression: [
      "2 ft 6 in to cm", "45 USD - 20%", "18 km / (12 km/h) to min",
      "2028-02-28 + 2 days", "median([12, 19, 14])", "sqrt(81 m^2)",
      "12 V * 100 Ah to Wh", "3 / 4 as %", "375 °F to °C",
      "5 km to mi", "today + 6 weeks", "2 h 30 min to min",
      "ceil(85 / 12)", "20% of 80 kg", "60 mph to km/h",
      "1 L / 2 h to mL/min", "4 cups to mL", "2 dozen eggs / (3 eggs/day)",
      "mean([5, 10, 15])", "pi * (3 m)^2",
    ],
  };
  const pick = (name, count, key = name) => rotate(key, pools[name], count);
  return { pick, rotate, firstProgram: pools.code[0] };
})();
if (typeof module !== "undefined") module.exports = arkIdeas;
