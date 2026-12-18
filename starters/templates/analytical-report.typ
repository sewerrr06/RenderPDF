#let data = json(sys.inputs.at("data", default: "data.json"))
#let ink = rgb("#203649")
#let accent = rgb("#087f86")
#let muted = rgb("#596f7d")
#let rule = rgb("#d6e3e7")
#set page(paper: "a4", margin: (x: 18mm, top: 22mm, bottom: 20mm),
  header: [
    #grid(columns: (1fr, auto), text(size: 8pt, fill: muted)[#data.organization], text(size: 8pt, fill: muted)[#data.period])
    #line(length: 100%, stroke: 0.5pt + rule)
  ],
  footer: context [
    #line(length: 100%, stroke: 0.5pt + rule)
    #grid(columns: (1fr, auto), text(size: 8pt, fill: muted)[Аналітичний звіт], text(size: 8pt, fill: muted)[#counter(page).display("1 / 1", both: true)])
  ])
#set text(font: ("Noto Sans", "Arial", "DejaVu Sans", "New Computer Modern"), lang: "uk", size: 10pt, fill: ink)
#set par(leading: 0.7em)
#show heading.where(level: 1): set text(size: 14pt, weight: "bold")
#text(fill: accent, weight: "bold", size: 9pt)[ANALYTICAL REPORT]
#v(4pt)
#text(size: 25pt, weight: "bold")[#data.title]
#v(3pt)
#text(fill: muted)[#data.period]
#v(5mm)
#let card(metric) = block(width: 100%, height: 29mm, fill: rgb("#eef5f6"), radius: 4pt, inset: 10pt)[
  #text(size: 9pt, fill: muted)[#metric.name]
  #linebreak()
  #box(text(size: 24pt, weight: "bold", fill: accent)[#metric.value])
  #linebreak()
  #text(size: 8pt, fill: muted)[#metric.change]
]
#grid(columns: (1fr, 1fr, 1fr), gutter: 7pt, ..data.metrics.map(card))
#v(6mm)
#heading(level: 1, numbering: none)[Резюме]
#data.summary
#v(4mm)
#heading(level: 1, numbering: none)[Деталізація показників]
#table(
  columns: (1fr, auto, auto, auto),
  align: (left, right, right, right),
  stroke: (x: none, y: 0.5pt + rule), inset: 8pt,
  fill: (_, row) => if row == 0 { rgb("#e1eef0") } else if calc.rem(row, 2) == 0 { rgb("#f7fafb") },
  table.header([*Період*], [*Показник*], [*План*], [*Зміна*]),
  ..data.rows.map(row => (row.period, row.actual, row.target, row.change)).flatten()
)
#v(5mm)
#heading(level: 1, numbering: none)[Рекомендації]
#list(..data.recommendations)
