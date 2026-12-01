// Descarga la calificación y las reseñas de Magatia desde la API de Google Places
// y las guarda en reviews.json, que la página lee al cargar.
//
// Uso local:  GOOGLE_PLACES_API_KEY=tu_clave node scripts/fetch-reviews.mjs
// Opcional:   GOOGLE_PLACE_ID=ChIJ...  (si no está, se busca el lugar por nombre y dirección)

import { readFile, writeFile } from 'node:fs/promises';

const KEY = process.env.GOOGLE_PLACES_API_KEY;
const QUERY = 'Magatia, Ituzaingó 836, La Paz, Entre Ríos';
const OUT = new URL('../reviews.json', import.meta.url);

if (!KEY) {
  console.error('Falta la variable GOOGLE_PLACES_API_KEY.');
  process.exit(1);
}

async function findPlaceId() {
  if (process.env.GOOGLE_PLACE_ID) return process.env.GOOGLE_PLACE_ID;
  const res = await fetch('https://places.googleapis.com/v1/places:searchText', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Goog-Api-Key': KEY,
      'X-Goog-FieldMask': 'places.id,places.displayName,places.formattedAddress',
    },
    body: JSON.stringify({ textQuery: QUERY, languageCode: 'es' }),
  });
  if (!res.ok) throw new Error(`Búsqueda del lugar falló (${res.status}): ${await res.text()}`);
  const place = (await res.json()).places?.[0];
  if (!place) throw new Error(`No se encontró "${QUERY}" en Google.`);
  console.log(`Lugar: ${place.displayName?.text}, ${place.formattedAddress} (${place.id})`);
  console.log('Tip: guardá ese ID como variable GOOGLE_PLACE_ID para saltear la búsqueda.');
  return place.id;
}

const id = await findPlaceId();
const res = await fetch(`https://places.googleapis.com/v1/places/${id}?languageCode=es`, {
  headers: {
    'X-Goog-Api-Key': KEY,
    'X-Goog-FieldMask': 'rating,userRatingCount,googleMapsUri,reviews',
  },
});
if (!res.ok) throw new Error(`Detalle del lugar falló (${res.status}): ${await res.text()}`);
const place = await res.json();

const data = {
  rating: place.rating ?? null,
  userRatingCount: place.userRatingCount ?? null,
  googleMapsUri: place.googleMapsUri ?? null,
  reviews: (place.reviews ?? []).map((r) => ({
    author: r.authorAttribution?.displayName ?? null,
    authorUri: r.authorAttribution?.uri ?? null,
    photo: r.authorAttribution?.photoUri ?? null,
    rating: r.rating,
    text: r.text?.text ?? r.originalText?.text ?? '',
    when: r.relativePublishTimeDescription ?? null,
    publishTime: r.publishTime ?? null,
  })),
};

// Solo reescribir el archivo si cambió algo (evita un commit diario sin cambios)
let previous = null;
try {
  const { updated, ...rest } = JSON.parse(await readFile(OUT, 'utf8'));
  previous = JSON.stringify(rest);
} catch {}

if (previous === JSON.stringify(data)) {
  console.log('Las reseñas no cambiaron.');
} else {
  await writeFile(OUT, JSON.stringify({ updated: new Date().toISOString(), ...data }, null, 2) + '\n');
  console.log(`Guardadas ${data.reviews.length} reseñas (${data.rating} estrellas, ${data.userRatingCount} en total).`);
}
