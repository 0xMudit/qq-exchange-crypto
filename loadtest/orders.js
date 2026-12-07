import http from 'k6/http';
import { check } from 'k6';

const baseURL = __ENV.BASE_URL || 'http://localhost:8080';
export const options = {
  vus: Number(__ENV.VUS || 25),
  duration: __ENV.DURATION || '30s',
  thresholds: {
    http_req_failed: ['rate<0.01'],
    http_req_duration: ['p(95)<500'],
  },
};

export default function () {
  const key = `load-${__VU}-${__ITER}-${Date.now()}`;
  const body = JSON.stringify({
    symbol: 'BTC-USDT',
    side: __ITER % 2 === 0 ? 'BUY' : 'SELL',
    price_ticks: 100000 + (__VU % 5),
    quantity_atoms: 1,
  });
  const response = http.post(`${baseURL}/api/orders`, body, {
    headers: { 'Content-Type': 'application/json', 'Idempotency-Key': key },
  });
  check(response, { 'order accepted': (r) => r.status === 202 });
}
