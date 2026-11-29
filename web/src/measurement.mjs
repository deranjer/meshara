import {
  BufferAttribute, BufferGeometry, Group, Line, LineBasicMaterial, Points, PointsMaterial,
  Raycaster, Vector2, Vector3,
} from 'three'

const clickTolerance = 4
const vertexTolerance = 9
const edgeTolerance = 7

export function mountMeasurement(canvas, camera, model, scene, render) {
  const raycaster = new Raycaster()
  const pointer = new Vector2()
  const group = new Group()
  const markerMaterial = new PointsMaterial({ color: '#ffb63c', size: 11, sizeAttenuation: false, depthTest: false })
  const lineMaterial = new LineBasicMaterial({ color: '#ffb63c', depthTest: false })
  const hoverMaterial = new PointsMaterial({ color: '#33e4ce', size: 8, sizeAttenuation: false, depthTest: false })
  const markers = new Points(makeGeometry(2), markerMaterial)
  const line = new Line(makeGeometry(2), lineMaterial)
  const hover = new Points(makeGeometry(1), hoverMaterial)
  group.add(line, markers, hover)
  for (const item of group.children) {
    item.frustumCulled = false
    item.renderOrder = 10
  }
  scene.add(group)
  let enabled = false
  let snapping = true
  let notify = () => {}
  let endpoints = []
  let press
  let hoverPosition
  let frame = 0

  function pick(clientX, clientY) {
    const rect = canvas.getBoundingClientRect()
    const x = clientX - rect.left
    const y = clientY - rect.top
    if (!rect.width || !rect.height || x < 0 || y < 0 || x >= rect.width || y >= rect.height) return
    pointer.set(2 * x / rect.width - 1, 1 - 2 * y / rect.height)
    raycaster.setFromCamera(pointer, camera)
    const [hit] = raycaster.intersectObjects(model.children, false)
    if (!hit) return
    if (!snapping || !hit.face) return { point: hit.point, source: 'surface' }

    const position = hit.object.geometry.getAttribute('position')
    const vertices = [hit.face.a, hit.face.b, hit.face.c].map((index) =>
      new Vector3().fromBufferAttribute(position, index).applyMatrix4(hit.object.matrixWorld),
    )
    const screen = vertices.map((vertex) => {
      const projected = vertex.clone().project(camera)
      return { x: (projected.x + 1) * rect.width / 2, y: (1 - projected.y) * rect.height / 2, visible: Math.abs(projected.z) <= 1 }
    })
    const vertex = closestVertex(screen, x, y)
    if (vertex !== -1) return { point: vertices[vertex], source: 'vertex' }
    const edge = closestEdge(screen, x, y)
    if (edge !== -1) {
      const point = new Vector3()
      raycaster.ray.distanceSqToSegment(vertices[edge], vertices[(edge + 1) % 3], undefined, point)
      return { point, source: 'edge' }
    }
    return { point: hit.point, source: 'surface' }
  }

  function clearHover() {
    if (frame) cancelAnimationFrame(frame)
    frame = 0
    hoverPosition = undefined
    setPoints(hover, [])
  }

  function syncEndpoints() {
    const points = endpoints.map(({ point }) => point)
    setPoints(markers, points)
    setPoints(line, points.length === 2 ? points : [])
    notify(endpoints.map(({ point, source }) => ({ point: point.toArray(), source })))
    render()
  }

  function clear() {
    endpoints = []
    clearHover()
    syncEndpoints()
  }

  function onDown(event) {
    if (!enabled || event.button !== 0 || !event.isPrimary) return
    press = { id: event.pointerId, x: event.clientX, y: event.clientY, dragged: false }
    clearHover()
    render()
  }

  function onMove(event) {
    if (!enabled || !event.isPrimary) return
    if (press?.id === event.pointerId) {
      press.dragged ||= Math.hypot(event.clientX - press.x, event.clientY - press.y) > clickTolerance
    }
    if (event.buttons || event.pointerType === 'touch') return
    hoverPosition = { x: event.clientX, y: event.clientY }
    if (frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      if (!hoverPosition) return
      const result = pick(hoverPosition.x, hoverPosition.y)
      setPoints(hover, result ? [result.point] : [])
      render()
    })
  }

  function onUp(event) {
    if (press?.id !== event.pointerId) return
    const click = !press.dragged && Math.hypot(event.clientX - press.x, event.clientY - press.y) <= clickTolerance
    press = undefined
    if (!enabled || !click) return
    const result = pick(event.clientX, event.clientY)
    if (!result) return
    if (endpoints.length === 2) endpoints = []
    endpoints.push(result)
    clearHover()
    syncEndpoints()
  }

  function onLeave() {
    clearHover()
    if (enabled) render()
  }

  function onCancel() {
    press = undefined
    onLeave()
  }

  const listeners = { pointerdown: onDown, pointermove: onMove, pointerup: onUp, pointerleave: onLeave, pointercancel: onCancel }
  for (const [event, listener] of Object.entries(listeners)) canvas.addEventListener(event, listener)

  return {
    setMode(active, snap, onChange) {
      const changed = snapping !== snap
      notify = onChange
      snapping = snap
      canvas.style.cursor = active ? 'crosshair' : ''
      if (enabled && !active) {
        press = undefined
        clear()
      } else if (active && changed) {
        clearHover()
        render()
      }
      enabled = active
    },
    clear,
    dispose() {
      clearHover()
      for (const [event, listener] of Object.entries(listeners)) canvas.removeEventListener(event, listener)
      scene.remove(group)
      for (const item of group.children) {
        item.geometry.dispose()
        item.material.dispose()
      }
    },
  }
}

function makeGeometry(capacity) {
  const geometry = new BufferGeometry()
  geometry.setAttribute('position', new BufferAttribute(new Float32Array(capacity * 3), 3))
  geometry.setDrawRange(0, 0)
  return geometry
}

function setPoints(item, points) {
  const positions = item.geometry.getAttribute('position')
  points.forEach((point, index) => positions.setXYZ(index, point.x, point.y, point.z))
  positions.needsUpdate = true
  item.geometry.setDrawRange(0, points.length)
  item.visible = points.length > 0
}

function closestVertex(vertices, x, y) {
  let best = vertexTolerance
  let index = -1
  vertices.forEach((point, candidate) => {
    const distance = Math.hypot(point.x - x, point.y - y)
    if (point.visible && distance <= best) {
      best = distance
      index = candidate
    }
  })
  return index
}

function closestEdge(vertices, x, y) {
  let best = edgeTolerance
  let index = -1
  vertices.forEach((a, candidate) => {
    const b = vertices[(candidate + 1) % 3]
    if (!a.visible || !b.visible) return
    const dx = b.x - a.x
    const dy = b.y - a.y
    const lengthSquared = dx * dx + dy * dy
    if (lengthSquared === 0) return
    const t = Math.max(0, Math.min(1, ((x - a.x) * dx + (y - a.y) * dy) / lengthSquared))
    const distance = Math.hypot(x - a.x - t * dx, y - a.y - t * dy)
    if (distance <= best) {
      best = distance
      index = candidate
    }
  })
  return index
}
