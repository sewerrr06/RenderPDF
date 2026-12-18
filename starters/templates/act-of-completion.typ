#let data = json(sys.inputs.at("data", default: "data.json"))
#let ink = rgb("#263b50")
#let accent = rgb("#206f76")
#let rule = rgb("#ccd9de")
#set page(paper: "a4", margin: (x: 20mm, top: 20mm, bottom: 22mm),
  footer: context [
    #line(length: 100%, stroke: 0.5pt + rule)
    #grid(columns: (1fr, auto), text(8pt)[Акт #data.number], text(8pt)[#counter(page).display("1 / 1", both: true)])
  ])
#set text(font: ("Noto Sans", "Arial", "DejaVu Sans", "New Computer Modern"), lang: "uk", size: 10.5pt, fill: ink)
#set par(leading: 0.8em)
#align(center)[
  #text(size: 9pt, fill: accent, weight: "bold")[ACT OF COMPLETION]
  #v(4pt)
  #text(size: 25pt, weight: "bold")[АКТ ВИКОНАНИХ РОБІТ]
  #v(4pt)
  № #data.number
]
#v(5mm)
#grid(columns: (1fr, 1fr), [#data.city], align(right)[#data.date])
#v(5mm)
Цей акт складено на підставі договору № *#data.contract* між наступними сторонами.
#v(4mm)
#let party(label, party) = block(width: 100%, fill: rgb("#eef5f6"), inset: 11pt, radius: 3pt)[
  #text(size: 9pt, weight: "bold", fill: accent)[#label]
  #linebreak()
  #text(size: 12pt, weight: "bold")[#party.name]
  #linebreak()
  Код: #party.id
  #linebreak()
  Представник: #party.representative
]
#grid(columns: (1fr, 1fr), gutter: 8mm,
  party("ВИКОНАВЕЦЬ / PROVIDER", data.provider),
  party("ЗАМОВНИК / CUSTOMER", data.customer)
)
#v(6mm)
Період виконання робіт: *#data.period*.
#v(4mm)
#table(
  columns: (auto, 1fr, auto, auto), align: (center, left, right, right),
  stroke: (x: none, y: 0.5pt + rule), inset: 8pt,
  fill: (_, row) => if row == 0 { rgb("#e5eef0") },
  table.header([*№*], [*Найменування робіт*], [*Обсяг*], [*Вартість*]),
  ..data.services.enumerate().map(pair => (
    str(pair.at(0) + 1), pair.at(1).description,
    pair.at(1).quantity, pair.at(1).amount
  )).flatten()
)
#v(3mm)
#align(right)[
  #block(width: 78mm, fill: rgb("#eef5f6"), inset: 9pt, radius: 3pt)[
    #grid(columns: (1fr, auto), gutter: 7pt, align: (left + horizon, right),
      [Загальна вартість],
      text(weight: "bold", size: 12pt)[#data.total #data.currency])
  ]
]
#v(6mm)
#data.acceptance
#v(10mm)
#block(breakable: false, width: 100%)[
  #grid(columns: (1fr, 1fr), gutter: 14mm,
    [
      *Від виконавця*
      #v(12mm)
      #line(length: 100%, stroke: 0.6pt + ink)
      #linebreak()
      #data.provider.representative
    ],
    [
      *Від замовника*
      #v(12mm)
      #line(length: 100%, stroke: 0.6pt + ink)
      #linebreak()
      #data.customer.representative
    ]
  )
]
