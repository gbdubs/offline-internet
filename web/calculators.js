// Starter sheets for the calculator. Each is plain calculator text that a
// person opens as their own copy and changes, in place of a fixed form.
"use strict";
const arkCalculators = (() => {
  const starters = [
    {
      id: "start", title: "Getting started", icon: "pencil", terms: "help tour how syntax examples variables units",
      purpose: "A tour of what the calculator understands.",
      text: `# Getting started
# Each line is worked out as you type. Click a result for its steps and other units.

# Numbers with units, converted with "to"
5 ft 6 in to cm
1 L / 2 h to mL/min
60 mph to km/h, m/s
170 cm to ft in

# Variables: name = value, then use the name below
battery = 12 V * 100 Ah
lamp = 10 W
Runtime: battery / lamp

# Things you count become units of their own
eggs = 3 dozen eggs
use = 2 eggs/day
Eggs last: eggs / use

# Your own units, with or without a size
unit cup_rice = 185 g
4 cup_rice to kg
unit serving

# Percentages
25% of 80 kg
80 kg + 15%
3 / 4 as %

# Dates and durations
today + 90 days
2027-03-01 - today

# Lists and statistics
readings = [128, 132, 125] mmHg
mean(readings)
max(readings) - min(readings)

# Functions
sqrt(9 m^2)
round(2.6 days)
pi * (3 ft)^2

# A blank line or heading starts a block. total adds the block above.
4.50 USD
3 USD
total
`,
    },
    {
      id: "water", title: "Water plan", icon: "droplet", guide: "water", guideTitle: "Water systems & filtration",
      terms: "drinking storage cooking hygiene washing gallons liters pets supply reserve",
      purpose: "How long stored water lasts, and how much more to store.",
      text: `# Water plan
# Change the numbers for your household. Volume cannot tell you whether water is safe to drink.
people = 3 people
days = 4 days
stock = 36 L

drink = 2 L/person/day
cook = 1 L/person/day
wash = 1 L/person/day
pets = 1 L/day
reserve = 25%

use = people * (drink + cook + wash) + pets
Supply lasts: stock / use
target = days * use + reserve
Still needed: max(target - stock, 0 L)
target to US gal

# Sources: Ready.gov, Water. CDC, How to Create and Store an Emergency Water Supply.
`,
    },
    {
      id: "pantry", title: "Pantry", icon: "leaf", guide: "agriculture", guideTitle: "Growing food",
      terms: "groceries food rice beans stock meals shopping shortfall calories servings dry prepared",
      purpose: "Which staple runs out first, and how much to buy.",
      text: `# Pantry
# Weigh usable stock. Keep dry and cooked amounts apart: cooking changes weight.
people = 2 people
days = 7 days

rice = 1 kg
rice_serving = 50 g/serving
rice_eaten = 2 servings/person/day
Rice lasts: rice / rice_serving / (people * rice_eaten)
Rice to buy: max(days * people * rice_eaten * rice_serving - rice, 0 g)

beans = 600 g
beans_serving = 50 g/serving
beans_eaten = 2 servings/person/day
Beans last: beans / beans_serving / (people * beans_eaten)
Beans to buy: max(days * people * beans_eaten * beans_serving - beans, 0 g)

Menu lasts: min(rice / rice_serving / (people * rice_eaten), beans / beans_serving / (people * beans_eaten))

# Food energy from the label
rice_kcal = 180 kcal/serving
Rice energy: rice / rice_serving * rice_kcal

# Source: FDA, How to Understand and Use the Nutrition Facts Label.
`,
    },
    {
      id: "power", title: "Battery and solar", icon: "bolt", guide: "power", guideTitle: "Power systems",
      terms: "battery watt amp voltage energy inverter solar loads power station runtime duty",
      purpose: "Battery runtime, daily use and solar balance.",
      text: `# Battery and solar
# Read volts and amp hours at the same battery voltage.
battery = 12 V * 100 Ah
efficiency = 85%
reserve = 20%
usable = battery * efficiency * (1 - reserve)

# Loads: running watts times the share of time each runs
light = 10 W
cooler = 100 W * 50%
load = light + cooler
Runtime: usable / load to h, days

# Solar: panel watts times equivalent hours of full sun
daily = load * 24 h/day
solar = 200 W * 4 h/day * 80%
Daily balance: solar - daily

# Motors can need several times their running watts to start. Check the manuals.
# Sources: US Department of Energy, Estimating Appliance and Home Electronic Energy Use. NREL, PVWatts.
`,
    },
    {
      id: "health", title: "Medicine and health records", icon: "medical", guide: "first-aid", guideTitle: "First aid",
      terms: "medicine medication prescription refill tablets doses blood pressure temperature fever elapsed time dates",
      purpose: "Prescription supply, dates, blood pressure and temperature.",
      text: `# Medicine and health records
# For record keeping only. Ask a health professional about symptoms or medication.

# Prescription supply
tablets = 60 tablets
dose = 2 tablets/day
Lasts: tablets / dose
Runs out: today + tablets / dose
Ask for a refill by: today + tablets / dose - 7 days

# Time between two dates
2027-03-01 - today
today + 6 weeks

# Blood pressure readings
systolic = [128, 132, 125] mmHg
diastolic = [82, 85, 80] mmHg
mean(systolic)
mean(diastolic)
range(systolic)

# Body temperature
38.2 °C to °F
100.4 °F to °C

# Sources: FDA, Use Medicines Wisely. Follow the prescription label.
`,
    },
    {
      id: "walk", title: "Walking time", icon: "route", terms: "hike trail distance speed breaks pace",
      purpose: "Estimate a walk at a steady pace, including rest stops.",
      text: `# Walking time
distance = 12 km
speed = 4 km/h
stops = 3
pause = 10 min

Moving: distance / speed to h
Resting: stops * pause
Total time: distance / speed + stops * pause to h, min`,
    },
    {
      id: "garden", title: "Soil for a raised bed", icon: "sprout", terms: "garden bags volume soil compost depth",
      purpose: "Find the volume of a rectangular bed and round up to whole bags.",
      text: `# Soil for a raised bed
length = 2 m
width = 1 m
depth = 15 cm
bag = 25 L

volume = length * width * depth to L
Bags to buy: ceil(volume / bag)
Left over: ceil(volume / bag) * bag - volume to L`,
    },
    {
      id: "recipe", title: "Scale a recipe", icon: "list", terms: "cooking baking bread ingredients flour portions servings",
      purpose: "Scale three ingredients to a new number of servings.",
      text: `# Scale a recipe
original = 6
wanted = 10
flour = 450 g
water = 300 mL
salt = 9 g

factor = wanted / original
Flour needed: flour * factor
Water needed: water * factor
Salt needed: salt * factor`,
    },
    {
      id: "rain", title: "Rainfall log", icon: "droplet", terms: "weather rain average mean range weekly total",
      purpose: "Compare seven daily readings and add up the week.",
      text: `# Rainfall log
rain = [0, 5, 2, 0, 8, 4, 2] mm

Weekly total: sum(rain) to mm, in
Daily average: mean(rain)
Median: median(rain)
Wettest day: max(rain)
Spread: range(rain)`,
    },
    {
      id: "fuel", title: "Trip fuel", icon: "car", terms: "road miles mileage gallon drive mpg reserve",
      purpose: "Estimate fuel for a trip from distance and average mileage.",
      text: `# Trip fuel
distance = 360 mi
mileage = 30 mpg
reserve = 15%

fuel = distance / mileage to US gal
Extra: fuel * reserve
With reserve: fuel * (1 + reserve) to US gal, L`,
    },
    {
      id: "paint", title: "Paint coverage", icon: "home", terms: "paint coats wall area cans coverage room",
      purpose: "Use the coverage on the label to estimate cans for a wall.",
      text: `# Paint coverage
width = 6 m
height = 3 m
coats = 2
coverage = 10 m2/L
can_size = 2.5 L

area = width * height
needed = area * coats / coverage to L
Cans to buy: ceil(needed / can_size)`,
    },
    {
      id: "handouts", title: "Print handouts", icon: "printer", terms: "printing copies sheets paper spare",
      purpose: "Work out how many sheets to print and how many spare copies that makes.",
      text: `# Print handouts
needed = 45 copies
layout = 4 copies/sheet
paper = ceil(needed / layout)
Printed: paper * layout
Spare copies: paper * layout - needed`,
    },
    {
      id: "loan", title: "Library return", icon: "calendar", terms: "book loan due date reminder weeks",
      purpose: "Calculate a return date and a day to check for renewals.",
      text: `# Library return
checkout = today
loan = 3 weeks
notice = 3 days
due = checkout + loan
Check for renewal: due - notice`,
    },
    {
      id: "rental", title: "Share a room rental", icon: "home", terms: "cost budget price split share bill rent",
      purpose: "Split an hourly rental and a flat cleaning fee equally.",
      text: `# Share a room rental
rental = 24 USD/h
booking = 3 h
cleanup = 18 USD
group_size = 6 people
bill = rental * booking + cleanup
Each pays: bill / group_size`,
    },
    {
      id: "frame", title: "Picture frame", icon: "camera", terms: "photo border width height perimeter",
      purpose: "Find the outside dimensions of a photo with an even border.",
      text: `# Picture frame
photo_width = 30 cm
photo_height = 40 cm
border = 5 cm
Outer width: photo_width + 2 * border
Outer height: photo_height + 2 * border`,
    },
  ];

  // The guide to the calculator's language: short lessons, each with an
  // example the guide works out live, so what it shows is what Ark does.
  // Text in `backticks` shows as code. errors lists example lines (from 0)
  // that fail on purpose, to show what a mistake looks like.
  const guide = [
    {
      id: "lines", title: "One line, one answer",
      intro: "A calculation is a list of lines. Ark works out each line as you type and shows its answer to the right. There is nothing to press.",
      example: `12 * 7
2 + 3 * 4
(2 + 3) * 4
2^10
17 / 4`,
      notes: [
        "Use `+` `-` `*` `/` and `^` for powers. Multiplying and dividing happen before adding and subtracting; use parentheses to change the order.",
        "Click any line to see its answer in other units and the steps Ark took, in the panel under the calculation.",
      ],
    },
    {
      id: "units", title: "Numbers with units",
      intro: "Write a unit after a number, the way you would on paper. Ark keeps track of the units through every step, so the answer comes out in the right one.",
      example: `5 kg
5 ft 6 in
3 h 20 min
1 ½ cups
12 V * 100 Ah
100 km / 2 h`,
      notes: [
        "Units combine as they should: volts times amp hours is watt hours, and distance over time is speed.",
        "Case matters where it changes the meaning: `mW` is a milliwatt and `MW` a megawatt. Say `US gal` or `imp gal`, since they differ.",
        "Every unit Ark knows is in the Unit glossary, with its other names.",
      ],
    },
    {
      id: "convert", title: "Converting",
      intro: "End a line with `to` and the unit you want. `as`, `in` and `->` work too.",
      example: `5 lb to kg
60 mph to km/h, m/s
170 cm to ft in
1 kWh -> MJ
5 kg to L`,
      errors: [4],
      notes: [
        "List several units after a comma to see them all. Two units with a space between, like `ft in`, give feet and inches together.",
        "Ark only converts between things that measure the same kind of quantity. The last line fails because a mass isn't a volume; the message says what's missing (here, a density).",
      ],
    },
    {
      id: "names", title: "Naming values",
      intro: "Give a value a name with `name = value`, then use the name on the lines below. Change the value at the top and every answer that uses it updates.",
      example: `battery = 12 V * 100 Ah
lamp = 10 W
battery / lamp
battery / lamp to days`,
      notes: [
        "Names use letters, digits and `_`, with no spaces: `daily_use`, `tank2`. Define a name before the line that uses it.",
        "Names can't be unit names or built-in words like `today`. Ark says so if you try.",
        "A good habit: put the numbers you might change at the top, each on its own named line.",
      ],
    },
    {
      id: "notes", title: "Headings, notes and labels",
      intro: "Words make a calculation easy to read later. A line starting with `#` is a heading or note. A label before a colon names an answer.",
      example: `# Lamp runtime
battery = 12 V * 100 Ah  # one deep-cycle battery
lamp = 10 W
Runtime: battery / lamp`,
      notes: [
        "Put `#` after a calculation to add a note to the end of its line. `//` works the same way.",
        "Labels show beside the answer, so you can tell results apart at a glance.",
      ],
    },
    {
      id: "count", title: "Counting things",
      intro: "A word after a number that isn't a unit, like `eggs` or `people`, becomes a counted thing in this calculation. Counted things cancel out when you divide, which keeps answers honest.",
      example: `eggs = 30 eggs
use = 4 eggs/day
eggs / use
people = 4 people
water = 1 US gal/person/day
people * water * 3 days`,
      notes: [
        "`eggs / use` gives days: the eggs cancel. `people * water` gives gallons per day: the people cancel.",
        "Counted things never convert to anything else. That is on purpose: 3 eggs is not 3 kilograms.",
        "Use one word for each thing. Ark knows `egg` and `eggs` are the same.",
      ],
    },
    {
      id: "own", title: "Units of your own",
      intro: "When something has a known size, define it once with `unit name = amount`. After that it converts like any other unit.",
      example: `unit cup_rice = 185 g
4 cup_rice to kg
unit serving
4 servings/day * 3 days`,
      notes: [
        "`unit serving`, with no size, makes a counted thing you can name before using it.",
        "The Calculator marks new and counted units in purple, so a misspelled unit stands out.",
      ],
    },
    {
      id: "rates", title: "Rates over time",
      intro: "Many questions are about how fast something is used. Write rates with a slash: `L/day`, `W`, `h/day`, `2 per day`.",
      example: `60 W * 5 h/day
ans to kWh/week
pills = 60 pills
pills / (2 pills/day)
dose_rate = 2 per day
10 mL * dose_rate`,
      notes: [
        "`ans` is the answer on the line above.",
        "Give every input its unit, rates too. Then a result that should be days comes out in days by itself, and a missing unit shows up as a plain number that looks wrong.",
        "Time out of a day is a rate too: `90 min / 3 days` is 30 min/day, and `to h` shows it in hours a day.",
      ],
    },
    {
      id: "percent", title: "Percentages",
      intro: "Percentages work the way people say them.",
      example: `25% of 80 kg
80 kg + 15%
80 kg - 25%
3 / 4 as %
30 cm as % of 1 m`,
      notes: ["`x + 15%` adds 15% of x. `as %` shows any plain ratio as a percentage."],
    },
    {
      id: "dates", title: "Dates and durations",
      intro: "`today` is today's date. Add a duration to get a date, or subtract two dates to get how long there is between them.",
      example: `today + 90 days
2027-03-01 - today
today + 1 month
supply = 100 mL / (5 mL * 2 per day)
Runs out: today + supply`,
      notes: [
        "Write dates as year-month-day: `2027-03-01`. `tomorrow`, `yesterday` and `now` work too.",
        "A date plus an answer works when the answer is a time, like the 10 days above. A plain number can't be added to a date.",
      ],
    },
    {
      id: "temps", title: "Temperatures",
      intro: "A temperature reading and a change in temperature are different things, so they are written differently.",
      example: `38.5 °C to °F
0 °C to K
10 Δ°C to Δ°F`,
      notes: ["Use `°C` and `°F` for readings, and `Δ°C` or `Δ°F` for how much a temperature changed. A rise of 10 Δ°C is 18 Δ°F, not 50 °F."],
    },
    {
      id: "lists", title: "Lists and averages",
      intro: "Put several numbers in square brackets to work with them together.",
      example: `bp = [128, 132, 125, 130] mmHg
mean(bp)
max(bp) - min(bp)
bp + 5 mmHg`,
      notes: ["Lists work with `sum`, `mean`, `median`, `min`, `max`, `range`, `stdev` and `count`. Adding to a list adds to each item."],
    },
    {
      id: "functions", title: "Functions and constants",
      intro: "Functions are written with parentheses after their name.",
      example: `sqrt(2 * gravity * 3 m)
pi * (0.5 m)^2
round(2.6 days)
round(1.234 kg, 0.05 kg)
ceil(17 / 4)`,
      notes: [
        "`round`, `floor` and `ceil` round to whole numbers, or to a step you give: `round(x, 0.5 kg)`.",
        "Others: `abs`, `cbrt`, `exp`, `ln`, `log`, `sin`, `cos`, `tan`, `asin`, `acos`, `atan` and `mod(a, b)`. Constants: `pi`, `e` and `gravity`.",
      ],
    },
    {
      id: "totals", title: "Totals",
      intro: "`total` adds up the answers above it, back to the last blank line or heading.",
      example: `# Weekly shopping
rice = 4.50 USD
beans = 3 USD
oil = 6.25 USD
total`,
      notes: ["Money works as a counted unit: `4.50 USD`. Write the currency after the number, with no symbol."],
    },
    {
      id: "mistakes", title: "When a line goes wrong",
      intro: "A line Ark can't work out is underlined in red, and the reason shows where its answer would be. The lines below are wrong on purpose.",
      example: `3 kg + 2 m
water = 5 L
water * dogs_per_day
today + 10`,
      errors: [0, 2, 3],
      notes: [
        "Adding unlike things: check that each side measures the same kind of quantity.",
        "An unknown name: define it on a line above first, or check its spelling.",
        "A plain number where a time belongs: give it a unit, like `today + 10 days`.",
        "Colours show how Ark read each word. If a word has a colour you didn't expect, Ark read it differently from what you meant:",
      ],
      legend: true,
    },
  ];
  return { starters, guide };
})();
if (typeof module !== "undefined") module.exports = arkCalculators;
