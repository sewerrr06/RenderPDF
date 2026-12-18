#let data = json(sys.inputs.at("data", default: "data.json"))
#let ink = rgb("#17384a")
#let gold = rgb("#b28645")
#let muted = rgb("#57727c")
#set page(paper: "a4", flipped: true, margin: 16mm,
  fill: rgb("#fcfbf6"))
#set text(font: ("Noto Sans", "Arial", "DejaVu Sans", "New Computer Modern"), lang: "uk", fill: ink, size: 12pt)
#place(center + horizon, rect(width: 100%, height: 100%, stroke: 1.5pt + gold, radius: 3pt))
#place(center + horizon, rect(width: 97%, height: 95%, stroke: 0.5pt + gold, radius: 2pt))
#align(center + horizon)[
  #text(weight: "bold", size: 12pt, fill: gold)[#data.issuer]
  #v(4mm)
  #text(size: 37pt, weight: "bold")[СЕРТИФІКАТ]
  #linebreak()
  #text(fill: muted, size: 12pt)[CERTIFICATE OF COMPLETION]
  #v(7mm)
  Цим засвідчується, що
  #v(3mm)
  #text(size: 32pt, weight: "bold")[#data.recipient]
  #v(2mm)
  #line(length: 100mm, stroke: 1pt + gold)
  #v(3mm)
  #data.description
  #v(2mm)
  #text(size: 20pt, weight: "bold")[#data.program]
  #v(8mm)
  #grid(columns: (1fr, 1fr), gutter: 18mm,
    [
      #line(length: 60mm, stroke: 0.6pt + ink)
      #linebreak()
      *#data.signer*
      #linebreak()
      #text(fill: muted, size: 9pt)[#data.signer_title]
    ],
    [
      #line(length: 60mm, stroke: 0.6pt + ink)
      #linebreak()
      *#data.date*
      #linebreak()
      #text(fill: muted, size: 9pt)[№ #data.number]
    ]
  )
]
