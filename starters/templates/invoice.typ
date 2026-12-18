#let data = json(sys.inputs.at("data", default: "data.json"))
#let ink = rgb("#17344b")
#let accent = rgb("#087f86")
#let muted = rgb("#526777")
#let pale = rgb("#edf5f5")
#let rule = rgb("#d6e3e7")
#let subtotal(item) = int(calc.round(item.quantity * item.unit_price_cents))
#let vat(item) = int(calc.round(subtotal(item) * item.vat_rate / 100))
#let sum(items, f) = items.fold(0, (total, item) => total + f(item))
#let money(cents) = {
  let amount = calc.abs(cents)
  let cents-part = str(calc.rem(amount, 100))
  let sign = if cents < 0 { "−" } else { "" }
  sign + str(int(calc.floor(amount / 100))) + "." + (if cents-part.len() == 1 { "0" } else { "" }) + cents-part
}
#set page(paper: "a4", margin: (x: 19mm, top: 18mm, bottom: 22mm),
  footer: context [
    #line(length: 100%, stroke: 0.5pt + rule)
    #grid(columns: (1fr, auto), text(size: 8pt, fill: muted)[Рахунок #data.number], text(size: 8pt, fill: muted)[#counter(page).display("1 / 1", both: true)])
  ])
#set text(font: ("Noto Sans", "Arial", "DejaVu Sans", "New Computer Modern"), size: 10pt, fill: ink, lang: "uk")
#set par(leading: 0.6em)

#block(fill: ink, radius: 5pt, inset: 15pt, width: 100%)[
  #grid(columns: (1fr, 0.75fr), gutter: 9mm,
    [
      #text(fill: rgb("#9bd7d5"), size: 9pt, weight: "bold")[РАХУНОК / INVOICE]
      #linebreak()
      #text(fill: white, size: 25pt, weight: "bold")[#data.number]
    ],
    align(right + horizon)[
      #set text(fill: white, size: 9pt)
      #grid(columns: (auto, auto), column-gutter: 9pt, row-gutter: 4pt, align: (left, right),
        [Дата / Issued], data.issued,
        [До / Due], data.due,
        [Валюта / Currency], data.currency,
      )
    ]
  )
]
#v(8mm)
#let party(label, party) = [
  #text(fill: accent, weight: "bold", size: 9pt)[#label]
  #linebreak()
  #text(size: 12pt, weight: "bold")[#party.name]
  #linebreak()
  #party.address
  #linebreak()
  Код / ID: #party.tax_id
  #linebreak()
  #party.email
]
#grid(columns: (1fr, 1fr), gutter: 12mm,
  party("ПОСТАЧАЛЬНИК / FROM", data.seller),
  party("ПОКУПЕЦЬ / BILL TO", data.buyer)
)
#v(6mm)
#table(
  columns: (1fr, auto, auto, auto, auto),
  align: (left, right, right, right, right),
  stroke: (x: none, y: 0.5pt + rule),
  inset: (x: 7pt, y: 9pt),
  fill: (_, row) => if row == 0 { pale } else if calc.rem(row, 2) == 0 { rgb("#f7fafb") },
  table.header(
    [*Опис / Item*], [*К-сть*], [*Ціна*], [*ПДВ*], [*Сума*]
  ),
  ..data.items.map(item => (
    item.description,
    str(item.quantity),
    money(item.unit_price_cents),
    str(item.vat_rate) + "%",
    money(subtotal(item))
  )).flatten()
)
#v(5mm)
#let rates = data.items.map(item => item.vat_rate).dedup().sorted()
#align(right)[
  #block(width: 86mm, fill: pale, radius: 4pt, inset: 12pt)[
    #grid(columns: (1fr, auto), column-gutter: 10pt, row-gutter: 6pt, align: (left, right),
      [Разом без ПДВ / Net], money(sum(data.items, subtotal)),
      ..rates.map(rate => (
        [ПДВ #str(rate)% / VAT], money(sum(data.items.filter(item => item.vat_rate == rate), vat))
      )).flatten()
    )
    #line(length: 100%, stroke: 1pt + accent)
    #grid(columns: (1fr, auto), column-gutter: 10pt, align: (left + horizon, right),
      text(size: 10pt, weight: "bold")[До сплати / Total],
      text(size: 15pt, weight: "bold", fill: accent)[#money(sum(data.items, subtotal) + sum(data.items, vat)) #data.currency]
    )
  ]
]
#v(8mm)
#block(breakable: false, width: 100%)[
  #line(length: 100%, stroke: 0.5pt + rule)
  #v(3mm)
  #grid(columns: (1fr, auto), gutter: 10mm,
    [
      #text(fill: accent, weight: "bold", size: 9pt)[БАНКІВСЬКІ РЕКВІЗИТИ / PAYMENT]
      #linebreak()
      *#data.seller.bank*
      #linebreak()
      IBAN: #data.seller.iban
      #v(3pt)
      #text(size: 9pt, fill: muted)[#data.notes]
    ],
    if data.at("qr_text", default: "") != "" {
      align(center)[
        #stack(spacing: 1pt,
          image("qr.png", width: 28mm),
          text(size: 8pt, fill: muted)[QR для оплати]
        )
      ]
    }
  )
]
