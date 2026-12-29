export function Portico() {
  return (
    <svg aria-hidden="true" viewBox="0 0 680 280">
      <defs>
        <linearGradient id="sea" x2="0" y2="1">
          <stop style={{ stopColor: "#5cb8ed" }} />
          <stop offset="1" style={{ stopColor: "#1564cd" }} />
        </linearGradient>
        <linearGradient id="sun" x2="0" y2="1">
          <stop style={{ stopColor: "#ff8556" }} />
          <stop offset="1" style={{ stopColor: "#ffc276" }} />
        </linearGradient>
        <g id="pillar">
          <path
            fill="#fff4da"
            d="M-21 17h42l5 224h-52zM-32 0h64v8H-32zM-29 8h58q0 10-8 11h-42q-8-1-8-11M-31 241h62v12h-62z"
          />
          <path
            fill="#96a9d4"
            d="M2 18h19l5 223H5zM3 0h29v8h-29zM3 9h26q0 9-8 10H3zM5 241h26v12H5z"
          />
          <path fill="#334a8e" opacity=".25" d="M-29 8h58v3h-58zm8 11h42v29zM-26 239h52v2h-52z" />
        </g>
      </defs>
      <circle cx="340" cy="85" r="38" fill="url(#sun)" />
      <path fill="#90b7e3" d="M0 145Q82 112 156 141T290 154T442 138T680 126V180H0Z" />
      <path
        fill="#537ec4"
        d="M0 126Q112 131 161 153T260 174H0ZM353 174Q415 164 464 140T578 123T680 92V174Z"
      />
      <path fill="url(#sea)" d="M0 173H680V280H0z" />
      <path stroke="#fff2cb" d="M316 179h49m-42 6h30m-19 7h21m-32 9h24m-13 10h12" />
      <path stroke="#c8ecff" d="M172 192h29m9 25h38m23-16h13m-18 32h40m-103 9h12" />
      <path fill="#fff" d="M235 204v-38l-19 38zm3 0v-26l12 26z" />
      <path fill="#223d7a" d="M211 207h43l-7 5h-30z" />
      <path fill="#fff1d3" d="M427 204h253v76H266z" />
      <path
        fill="#8ca5d5"
        d="M419 210l261 12v-7l-231-8zM461 221l219 19v-9l-181-14zM524 235l156 27v-12l-107-19zM611 247l61 33h8v-15l-31-18z"
      />
      <path fill="#516ba3" d="M416 76 615 0h65v73l-264 15z" />
      <path fill="#fff1d3" d="M416 76 551 0h77L434 88h-18z" />
      <use href="#pillar" transform="translate(434 84) scale(.5)" />
      <use href="#pillar" transform="translate(480 64) scale(.62)" />
      <use href="#pillar" transform="translate(548 35) scale(.79)" />
      <use href="#pillar" transform="translate(642 -6)" />
    </svg>
  );
}
